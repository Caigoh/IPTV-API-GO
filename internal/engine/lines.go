package engine

import "github.com/Caigoh/IPTV-API-GO/internal/model"

type lineBucket struct {
	Tier       string
	Candidates []*model.Candidate
}

type lineAssign struct {
	tier      string
	donorTier string
	primary   *model.Candidate
}

func tierRank(tier string) int {
	switch tier {
	case TierUHD:
		return 0
	case TierHD:
		return 1
	default:
		return 2
	}
}

// buildLineBuckets turns the tested candidates of one channel into up to three
// ordered tier pools (uhd / hd / sd). Each pool is a same-tier failover list:
// explicit resolution groups keep all their candidates, while missing tiers
// are filled by splitting the largest group so the first three lines still
// have distinct primaries and share the same-quality backups.
func buildLineBuckets(items []*model.Candidate) []lineBucket {
	if len(items) == 0 {
		return nil
	}
	groups := map[string][]*model.Candidate{}
	present := map[string]bool{}
	for _, tier := range tierOrder {
		for _, c := range items {
			t := c.Tier
			if t == "" {
				t = TierSD
			}
			if t == tier {
				groups[tier] = append(groups[tier], c)
				present[tier] = true
			}
		}
	}
	target := len(items)
	if target > 3 {
		target = 3
	}
	var assigns []lineAssign
	for _, tier := range tierOrder {
		if present[tier] {
			assigns = append(assigns, lineAssign{tier: tier, donorTier: tier})
		}
	}
	countDonor := func(donor string) int {
		n := 0
		for _, a := range assigns {
			if a.donorTier == donor {
				n++
			}
		}
		return n
	}
	for len(assigns) < target {
		newTier := ""
		for _, tier := range tierOrder {
			found := false
			for _, a := range assigns {
				if a.tier == tier {
					found = true
					break
				}
			}
			if !found {
				newTier = tier
				break
			}
		}
		if newTier == "" {
			break
		}
		donorTier := ""
		bestSpare := 0
		for _, tier := range tierOrder {
			spare := len(groups[tier]) - countDonor(tier)
			if spare > bestSpare {
				bestSpare = spare
				donorTier = tier
			}
		}
		if donorTier == "" {
			break
		}
		assigns = append(assigns, lineAssign{tier: newTier, donorTier: donorTier})
	}
	// For every donor group assign its best candidates to the highest tier
	// line first, so split lines keep primary quality ordered.
	for _, donor := range tierOrder {
		var idxs []int
		for i, a := range assigns {
			if a.donorTier == donor {
				idxs = append(idxs, i)
			}
		}
		// assigns is small (<=3); insertion sort by tier rank.
		for i := 1; i < len(idxs); i++ {
			for j := i; j > 0 && tierRank(assigns[idxs[j]].tier) < tierRank(assigns[idxs[j-1]].tier); j-- {
				idxs[j], idxs[j-1] = idxs[j-1], idxs[j]
			}
		}
		for k, ai := range idxs {
			if k < len(groups[donor]) {
				assigns[ai].primary = groups[donor][k]
			}
		}
	}
	// Final output order is always uhd -> hd -> sd.
	for i := 1; i < len(assigns); i++ {
		for j := i; j > 0 && tierRank(assigns[j].tier) < tierRank(assigns[j-1].tier); j-- {
			assigns[j], assigns[j-1] = assigns[j-1], assigns[j]
		}
	}
	out := make([]lineBucket, 0, len(assigns))
	for _, a := range assigns {
		if a.primary == nil {
			continue
		}
		pool := make([]*model.Candidate, 0, len(groups[a.donorTier]))
		pool = append(pool, a.primary)
		for _, c := range groups[a.donorTier] {
			if c != a.primary {
				pool = append(pool, c)
			}
		}
		out = append(out, lineBucket{Tier: a.tier, Candidates: pool})
	}
	return out
}

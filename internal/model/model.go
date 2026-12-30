package model

// Candidate is one playable URL found for a channel.
type Candidate struct {
	URL         string
	Name        string
	Source      string // whitelist | local | subscribe | history | cctv
	Headers     map[string]string
	CCTVSlug    string
	IPvType     string // ipv4 | ipv6
	Whitelist   bool
	Supply      bool
	OK          bool
	Speed       float64 // MiB/s
	Width       int
	Height      int
	Resolution  string
	Tier        string // uhd | hd | sd
	TierLabel   string // 超清 | 高清 | 标清
	BitrateKbps int
	Codec       string
	LatencyMs   int
	Error       string
}

// Channel is one template entry with its candidates and final results.
type Channel struct {
	Name       string
	Group      string
	Candidates []*Candidate
	Results    []*Candidate
}

// Template is the ordered channel list from user_demo.txt.
type Template struct {
	Groups   []string
	Channels []*Channel
	byName   map[string]*Channel
}

func NewTemplate() *Template {
	return &Template{byName: map[string]*Channel{}}
}

func (t *Template) Add(group, name string) *Channel {
	if c, ok := t.byName[name]; ok {
		return c
	}
	found := false
	for _, g := range t.Groups {
		if g == group {
			found = true
			break
		}
	}
	if !found {
		t.Groups = append(t.Groups, group)
	}
	ch := &Channel{Name: name, Group: group}
	t.Channels = append(t.Channels, ch)
	t.byName[name] = ch
	return ch
}

func (t *Template) Find(name string) *Channel {
	return t.byName[name]
}

func (t *Template) IsEmpty() bool { return len(t.Channels) == 0 }

// ResultStats describes the current output files for the panel.
type ResultStats struct {
	Exists     bool     `json:"exists"`
	Channels   int      `json:"channels"`
	URLs       int      `json:"urls"`
	Groups     int      `json:"groups"`
	Size       int64    `json:"size"`
	MTime      float64  `json:"mtime"`
	FirstLines []string `json:"first_lines,omitempty"`
	UpdateLine string   `json:"update_line,omitempty"`
}

// RunState is the persisted status of the latest update run.
type RunState struct {
	Status          string  `json:"status"`
	Message         string  `json:"message,omitempty"`
	StartedAt       float64 `json:"started_at,omitempty"`
	UpdatedAt       float64 `json:"updated_at,omitempty"`
	DurationSeconds float64 `json:"duration_seconds,omitempty"`
}

// RuntimeProcess is shown in the panel process list.
type RuntimeProcess struct {
	PID       int     `json:"pid,omitempty"`
	Alive     bool    `json:"alive"`
	StartedAt float64 `json:"started_at,omitempty"`
	Restarts  int     `json:"restarts,omitempty"`
}

// RuntimeEvent is one line in the panel event feed.
type RuntimeEvent struct {
	Time float64 `json:"time"`
	Text string  `json:"text"`
}

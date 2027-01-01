package cctv

import (
	"crypto/rand"
	"math/big"
	"strings"
)

// deviceTemplate is one entry of the legacy device-profile pool. Keeping a
// small pool lets the gateway rotate identity when the upstream marks a
// device as rate-limited (HTTP 400 from live/v1/01), just like the original
// ysp-live resolver does.
type deviceTemplate struct {
	Source, Brand, Manufacturer, Model, ReportModel    string
	Hardware, Board, VersionID, ScreenParam, CastModel string
}

var deviceProfilePool = []deviceTemplate{
	{"sony_8k_pool.XR-85Z9K", "Sony", "Sony", "XR-85Z9K", "XR85Z9K", "mt5895", "mt5895", "SONYTV.2022.XR_85Z9K", "7680-4320-280", "XR-85Z9K"},
	{"sony_8k_pool.XR-75Z9K", "Sony", "Sony", "XR-75Z9K", "XR75Z9K", "mt5895", "mt5895", "SONYTV.2022.XR_75Z9K", "7680-4320-260", "XR-75Z9K"},
	{"sony_8k_pool.KD-98ZG9", "Sony", "Sony", "KD-98ZG9", "KD98ZG9", "mt5893", "mt5893", "SONYTV.2019.KD_98ZG9", "7680-4320-320", "KD-98ZG9"},
	{"samsung_8k_pool.QA85QN900C", "Samsung", "Samsung", "QA85QN900C", "QA85QN900C", "s5e9935", "neo8k", "SAMSUNGTV.2023.QN900C", "7680-4320-280", "QA85QN900C"},
	{"samsung_8k_pool.QA75QN900C", "Samsung", "Samsung", "QA75QN900C", "QA75QN900C", "s5e9935", "neo8k", "SAMSUNGTV.2023.QN900C", "7680-4320-260", "QA75QN900C"},
	{"samsung_8k_pool.QA85QN900D", "Samsung", "Samsung", "QA85QN900D", "QA85QN900D", "s5e9945", "neo8k", "SAMSUNGTV.2024.QN900D", "7680-4320-280", "QA85QN900D"},
	{"samsung_8k_pool.QA98QN990C", "Samsung", "Samsung", "QA98QN990C", "QA98QN990C", "s5e9935", "neo8k", "SAMSUNGTV.2023.QN990C", "7680-4320-320", "QA98QN990C"},
	{"lg_8k_pool.OLED88Z3PCA", "LG", "LGE", "OLED88Z3PCA", "OLED88Z3PCA", "alpha9gen6", "lg8k", "LGTV.2023.OLED88Z3", "7680-4320-320", "OLED88Z3PCA"},
	{"lg_8k_pool.OLED77Z3PCA", "LG", "LGE", "OLED77Z3PCA", "OLED77Z3PCA", "alpha9gen6", "lg8k", "LGTV.2023.OLED77Z3", "7680-4320-260", "OLED77Z3PCA"},
	{"lg_8k_pool.86QNED99", "LG", "LGE", "86QNED99", "86QNED99", "alpha9gen4", "lg8k", "LGTV.2021.86QNED99", "7680-4320-300", "86QNED99"},
	{"tcl_8k_pool.85X925PRO", "TCL", "TCL", "85X925 PRO", "85X925PRO", "mt9615", "tcl8k", "TCLTV.2021.X925PRO", "7680-4320-280", "85X925 PRO"},
	{"tcl_8k_pool.75X925PRO", "TCL", "TCL", "75X925 PRO", "75X925PRO", "mt9615", "tcl8k", "TCLTV.2021.X925PRO", "7680-4320-260", "75X925 PRO"},
}

func sanitizeProfileID(value string) string {
	var b strings.Builder
	lastUnderscore := false
	for _, ch := range value {
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') {
			b.WriteRune(ch)
			lastUnderscore = false
		} else if !lastUnderscore {
			b.WriteByte('_')
			lastUnderscore = true
		}
	}
	return strings.Trim(strings.ToLower(b.String()), "_")
}

func profileFromTemplate(t deviceTemplate, androidID, mac string) deviceProfile {
	brandID := sanitizeProfileID(t.Brand)
	modelID := sanitizeProfileID(t.Model)
	device := brandID + "_" + modelID
	product := device
	parts := strings.Split(t.ScreenParam, "-")
	resolution := "3840*2160"
	if len(parts) >= 2 && parts[0] != "" && parts[1] != "" {
		resolution = parts[0] + "*" + parts[1]
	}
	return deviceProfile{
		AndroidID: androidID, Mac: mac, Hardware: t.Hardware, Board: t.Board,
		Brand: t.Brand, Device: device, Manufacturer: t.Manufacturer,
		Model: t.Model, Product: product, Tags: "release-keys", BuildType: "user",
		User: "build", Resolution: resolution,
		Display:     t.Model + "-user 13 " + t.VersionID + " 2024 release-keys",
		VersionID:   t.VersionID,
		Host:        brandID + "-tv-build",
		Fingerprint: t.Manufacturer + "/" + product + "/" + device + ":13/" + t.VersionID + "/2024:user/release-keys",
		ReportModel: t.ReportModel,
	}
}

func randomDeviceTemplate() deviceTemplate {
	n, err := rand.Int(rand.Reader, big.NewInt(int64(len(deviceProfilePool))))
	if err != nil {
		return deviceProfilePool[0]
	}
	return deviceProfilePool[n.Int64()]
}

func stateFromTemplate(t deviceTemplate) *deviceState {
	profile := profileFromTemplate(t, randomHex(16), randomMAC())
	return &deviceState{
		SchemaVersion: 1, ProfileSource: t.Source,
		Profile: profile, ScreenParam: t.ScreenParam, CastModel: t.CastModel,
		XUID: computeXUID(profile), UpdatedAt: nowSeconds(),
	}
}

package cctv

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Device-protocol constants mirrored from the legacy Yangshipin resolver.
const (
	devAK                 = "9f5c54c4ed0e50109b800f7e28fec205"
	devRSAKeyB64          = "MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAkKeLy4ywWLSnBkwRyqYgF3HMIj05V5uuh5HjyEsZOWnu1NHu3jPQv3sr32wwQNYv5qapsNXmNgLUDHtgHZxqPQAYXltjSRc0qhcD286t62wOIHId8zXS3s1Jy4rgU4qjQWzI9rp/1sE0pMsmwTaJa4zuJ5iz8VwF8Av5oJ1k+HxY+/HLnjNlW1hmWLpuDYmkZYuAoTHa1VGeHQh9FEKI8ZcL3GTQphShUoC+Kg3P1hGUVTtCYapmzPS5lkAdwebuzwvTCfGiTErYZCnPBUSeV7BVlgjtLYIi29KvF0a8FHsJMfe/UdHcyW/RihsIYOtDQcRRpFGXyPXbVrzFJse24QIDAQAB"
	devAppChannel         = "dangbei"
	devAppVersion         = "1.4.1"
	devAppName            = "央视频电视投屏助手"
	devLiveUserID         = "BAEBFF2B-C516-4F34-ABC0-A824A6461CBD"
	devReportAppKey       = "1178c84d-4818-44ff-b415-02106e87e144"
	devAcceptLang         = "zh-CN,zh;q=0.8"
	deviceControlInterval = time.Second
	devAPIStart           = "https://ytpaddr.cctv.cn/gsnw/api/app/start/v1/01"
	devCloudGet           = "https://ytpcloudws.cctv.cn/cloudps/wssapi/device/v2/get"
	devCloudRegister      = "https://ytpcloudws.cctv.cn/cloudps/wssapi/device/v2/register"
	devReportSingle       = "https://ytpdata.cctv.cn/das/app/data/message/single"
	devLiveV101           = "https://ytpaddr.cctv.cn/gsnw/api/live/v1/01"
	devLiveV102           = "https://ytpaddr.cctv.cn/gsnw/api/live/v1/02"
	devVDNGetStream       = "https://ytpvdn.cctv.cn/cctvmobileinf/rest/cctv/videoliveUrl/getstream"
)

// devBackendLiveIDs are the 26 channels served by the legacy high-bitrate
// device protocol; all other channels stay on 1080p bkliveinfo.
var devBackendLiveIDs = map[string]string{
	"cctv1": "Live1717729995180256", "cctv2": "Live1718261577870260",
	"cctv3": "Live1718261955077261", "cctv4": "Live1718276148119264",
	"cctv5": "Live1719474204987287", "cctv5p": "Live1719473996025286",
	"cctv7": "Live1718276412224269", "cctv8": "Live1718276458899270",
	"cctv9": "Live1718276503187272", "cctv10": "Live1718276550002273",
	"cctv11": "Live1718276603690275", "cctv12": "Live1718276623932276",
	"cctv13": "Live1718276575708274", "cctv14": "Live1718276498748271",
	"cctv15": "Live1718276319614267", "cctv16": "Live1718276256572265",
	"cctv17": "Live1718276138318263", "cctv4k": "Live1767871224782105",
	"cctv8k": "Live1688400593818102", "cctv164k": "Live1704966749996185",
	"cgtn": "Live1719392219423280", "cgtnfr": "Live1719392670442283",
	"cgtnru": "Live1719392779653284", "cgtnar": "Live1719392885692285",
	"cgtnes": "Live1719392560433282", "cgtndoc": "Live1719392360336281",
}

type deviceProfile struct {
	AndroidID    string `json:"android_id"`
	Board        string `json:"board"`
	Brand        string `json:"brand"`
	BuildType    string `json:"build_type"`
	Device       string `json:"device"`
	Display      string `json:"display"`
	Fingerprint  string `json:"fingerprint"`
	Hardware     string `json:"hardware"`
	Host         string `json:"host"`
	Mac          string `json:"mac"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Product      string `json:"product"`
	ReportModel  string `json:"report_model"`
	Resolution   string `json:"resolution"`
	Tags         string `json:"tags"`
	User         string `json:"user"`
	VersionID    string `json:"version_id"`
}

type deviceState struct {
	SchemaVersion int           `json:"schema_version"`
	ProfileSource string        `json:"profile_source"`
	Profile       deviceProfile `json:"profile"`
	ScreenParam   string        `json:"screen_param"`
	CastModel     string        `json:"cast_model"`
	XUID          string        `json:"x_uid"`
	CloudGUID     string        `json:"cloud_guid"`
	RegisteredAt  float64       `json:"registered_at"`
	UpdatedAt     float64       `json:"updated_at"`
}

type deviceIdentity struct {
	profile deviceProfile
	xuid    string
	xfp     string
	ts      int64
	headers map[string]string
}

func defaultDeviceState() *deviceState {
	return stateFromTemplate(randomDeviceTemplate())
}

func loadDeviceState(path string) (*deviceState, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return defaultDeviceState(), false
	}
	var st deviceState
	if err := json.Unmarshal(data, &st); err != nil || len(st.Profile.AndroidID) != 16 || st.Profile.Mac == "" {
		return defaultDeviceState(), false
	}
	st.XUID = computeXUID(st.Profile)
	if st.ScreenParam == "" {
		st.ScreenParam = "7680-4320-280"
	}
	if st.CastModel == "" {
		st.CastModel = st.Profile.Model
	}
	return &st, true
}

func saveDeviceState(path string, st *deviceState) {
	if path == "" || st == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func randomHex(n int) string {
	b := make([]byte, (n+1)/2)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)[:n]
}

func randomMAC() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	b[0] = (b[0] | 2) & 0xfe
	return fmt.Sprintf("%02x:%02x:%02x:%02x:%02x:%02x", b[0], b[1], b[2], b[3], b[4], b[5])
}

func nowSeconds() float64 { return float64(time.Now().UnixNano()) / 1e9 }

func nowMillis() int64 { return time.Now().UnixMilli() }

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func sha1Upper(s string) string {
	sum := sha1.Sum([]byte(s))
	return strings.ToUpper(hex.EncodeToString(sum[:]))
}

func javaStringHash(value string) int32 {
	var h int32
	for _, r := range value {
		h = h*31 + int32(r)
	}
	return h
}

func javaUUIDFromHashes(msb, lsb int32) string {
	return fmt.Sprintf("%016x%016x", uint64(int64(msb)), uint64(int64(lsb)))
}

func computeXUID(p deviceProfile) string {
	build := "1698" + p.Hardware + p.Board + p.Brand + p.Device + p.Manufacturer + p.Model + p.Product + p.Tags + p.BuildType + p.User + p.Resolution + p.Mac
	uuid := javaUUIDFromHashes(javaStringHash(build), javaStringHash(p.Model))
	return sha1Upper(p.AndroidID + "|" + uuid)
}

func nativeDay0Ms(nowSec int64) int64 {
	return 86400000*((nowSec+28800)/86400) - 28800000
}

func computeFingerprint(xuid string, nowMs int64) (string, int64) {
	day0 := nativeDay0Ms(nowMs / 1000)
	first := sha256Hex(fmt.Sprintf("%s%s%d%d", devAK, xuid, nowMs, day0))
	return sha256Hex(first), nowMs
}

func newDeviceIdentity(st *deviceState) *deviceIdentity {
	xuid := computeXUID(st.Profile)
	now := nowMillis()
	xfp, ts := computeFingerprint(xuid, now)
	headers := map[string]string{
		"Accept":          "application/json",
		"Accept-Language": devAcceptLang,
		"Referer":         "api.cctv.cn",
		"User-Agent":      "cctv_app_tv",
		"UID":             st.Profile.AndroidID,
		"appChannel":      devAppChannel,
		"X-Uid":           xuid,
		"X-Fingerprint":   xfp,
		"X-Version":       devAppVersion,
		"Content-Type":    "application/json; charset=utf-8",
		"Connection":      "Keep-Alive",
		"Accept-Encoding": "gzip",
		"Cache-Control":   "no-cache",
	}
	return &deviceIdentity{profile: st.Profile, xuid: xuid, xfp: xfp, ts: ts, headers: headers}
}

func newUUIDv4() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func freshDeviceHeaders(tpl map[string]string, contentType, accept string, forceTS int64) map[string]string {
	h := map[string]string{}
	if accept != "" {
		h["Accept"] = accept
	}
	reqTS := forceTS
	if reqTS == 0 {
		reqTS = nowMillis()
	}
	h["X-Timestamp"] = fmt.Sprintf("%d", reqTS)
	h["X-Nonce"] = newUUIDv4()
	for _, k := range []string{"Accept-Language", "Referer", "User-Agent", "UID", "appChannel", "X-Uid", "X-Fingerprint", "X-Version"} {
		if v, ok := tpl[k]; ok {
			h[k] = v
		}
	}
	if contentType != "" {
		h["Content-Type"] = contentType
	}
	for _, k := range []string{"Connection", "Accept-Encoding", "Cache-Control"} {
		if v, ok := tpl[k]; ok {
			h[k] = v
		}
	}
	return h
}

func truncRunes(s string, limit int) string {
	if limit < 0 {
		return s
	}
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:limit])
}

func inferOSVersion(p deviceProfile) string {
	if idx := strings.Index(p.Fingerprint, ":"); idx >= 0 {
		tail := p.Fingerprint[idx+1:]
		if slash := strings.Index(tail, "/"); slash >= 0 {
			return tail[:slash]
		}
		return tail
	}
	return ""
}

func reportModel(p deviceProfile) string {
	if p.ReportModel != "" {
		return p.ReportModel
	}
	m := strings.ReplaceAll(p.Model, p.Manufacturer, "")
	return strings.ReplaceAll(m, " ", "")
}

func buildReportCommonValue(p deviceProfile, xuid, appChannel, version, sdkVersion string, dataTimeMs int64) map[string]any {
	field := func(v string, limit int) string { return truncRunes(v, limit) }
	v := map[string]any{
		"cctv_id": field(xuid, 64), "device_id": field(p.AndroidID, 64), "idfa": "", "idfv": "", "user_id": "",
		"app_key": field(devReportAppKey, 64), "imei": "", "android_id": field(p.AndroidID, 64), "mac": field(p.Mac, 64),
		"device_builder_type": field(p.BuildType, 64), "device_hardware": field(p.Hardware, 64), "device_board": field(p.Board, 64),
		"device_brand": field(p.Brand, 64), "device_params": field(p.Device, 64), "device_display": field(p.Display, 64),
		"device_version_id": field(p.VersionID, 64), "device_host": field(p.Host, 128), "device_product": field(p.Product, 64),
		"device_tags": field(p.Tags, 64), "device_user": field(p.User, 30), "device_fingerprint": field(p.Fingerprint, 128),
		"device_manufacturer": field(p.Manufacturer, 64), "device_model": field(reportModel(p), 50),
		"device_resolution": field(p.Resolution, 20), "system_type": "Android", "device_type": "TV", "app_language": "CHINESE",
		"app_version": field(version, 30), "sdk_version": field(sdkVersion, 30), "os_version": field(inferOSVersion(p), 20),
		"app_channel": field(appChannel, 50), "data_time": field(fmt.Sprintf("%d", dataTimeMs), 13),
	}
	return v
}

func compactJSONBytes(v any, escapeSlashes bool) []byte {
	// encoding/json sorts map keys, matching Python json.dumps(sort_keys=True).
	b, _ := json.Marshal(v)
	if escapeSlashes {
		b = []byte(strings.ReplaceAll(string(b), "/", "\\/"))
	}
	return b
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func normalizeAESKey(value string) []byte {
	raw := []byte(value)
	out := make([]byte, 32)
	copy(out, raw)
	return out
}

func aesGCMDecryptB64(value, key string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return "", fmt.Errorf("base64 decode failed: %w", err)
	}
	if len(raw) <= 12 {
		return "", fmt.Errorf("AES-GCM payload too short")
	}
	block, err := aes.NewCipher(normalizeAESKey(key))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, raw[:12], raw[12:], nil)
	if err != nil {
		return "", fmt.Errorf("AES-GCM decrypt failed")
	}
	return string(plain), nil
}

func aesGCMEncryptB64(value, key string) (string, error) {
	block, err := aes.NewCipher(normalizeAESKey(key))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, 12)
	_, _ = rand.Read(nonce)
	ct := gcm.Seal(nil, nonce, []byte(value), nil)
	return base64.StdEncoding.EncodeToString(append(nonce, ct...)), nil
}

func rsaEncryptDeviceID(deviceID string) (string, error) {
	der, err := base64.StdEncoding.DecodeString(devRSAKeyB64)
	if err != nil {
		return "", err
	}
	pubAny, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return "", err
	}
	pub, ok := pubAny.(*rsa.PublicKey)
	if !ok {
		return "", fmt.Errorf("invalid RSA public key")
	}
	chunkSize := pub.Size() - 2*32 - 2
	data := []byte(deviceID)
	var out []byte
	for off := 0; off < len(data); off += chunkSize {
		end := off + chunkSize
		if end > len(data) {
			end = len(data)
		}
		part, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, data[off:end], nil)
		if err != nil {
			return "", err
		}
		out = append(out, part...)
	}
	return base64.StdEncoding.EncodeToString(out), nil
}

func generateAppRandomStr() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	r := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	r2 := uint32(b[4])<<8 | uint32(b[5])
	r3 := uint32(b[6])<<8 | uint32(b[7])
	return fmt.Sprintf("%08x-0000-%04x-0000-00000000%04x", r, r2, r3)
}

func computeVDNCode(appSecret string) (sign, randomStr string) {
	r := generateAppRandomStr()
	return md5Hex(devAK + appSecret + r), r
}

func buildVDNAppCommon(version string) string {
	b, _ := json.Marshal(map[string]string{
		"adid": "", "av": version, "an": devAppName, "ap": "cctv_app_tv",
	})
	return string(b)
}

func defaultPlaybackHeaders(androidID string) map[string]string {
	return map[string]string{
		"UID": androidID, "APPID": devAK, "Referer": "api.cctv.cn", "User-Agent": "cctv_app_tv",
	}
}

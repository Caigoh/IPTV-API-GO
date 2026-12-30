// Package cctv implements a native Go Yangshipin (央视频) live gateway:
// channel catalog, bkliveinfo signed requests, playlist rewriting, segment
// proxying with an in-memory LRU cache, and the legacy-compatible HTTP API.
package cctv

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	ckPlatform = 4330403
	ckAppVer   = "V8.22.1035.3031"
)

var (
	ckTEA  = mustHex("59b2f7cf725ef43c34fdd7c123411ed3")
	ckGTEA = mustHex("110DBEC10C23E7D2E56A1CAD6914EF1B")
	ckXOR  = []byte{132, 46, 237, 8, 240, 102, 230, 234, 72, 180, 202, 169, 145, 237, 111, 243}
	ckGXOR = []byte{179, 201, 83, 160, 105, 19, 173, 77}
)

func mustHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

type CKey struct {
	CKey   string
	GUID   string
	TS     int64
	FlowID string
}

var (
	randomSource io.Reader = rand.Reader
	nowTime                = time.Now
)

func randBytes(n int) []byte {
	b := make([]byte, n)
	_, _ = io.ReadFull(randomSource, b)
	return b
}

func teaBlock(block []byte, key []byte) [8]byte {
	y := binary.BigEndian.Uint32(block[0:4])
	z := binary.BigEndian.Uint32(block[4:8])
	var k [4]uint32
	for i := 0; i < 4; i++ {
		k[i] = binary.BigEndian.Uint32(key[i*4 : i*4+4])
	}
	const delta uint32 = 2654435769
	var sum uint32
	for i := 0; i < 16; i++ {
		sum += delta
		y += ((z << 4) + k[0]) ^ (z + sum) ^ ((z >> 5) + k[1])
		z += ((y << 4) + k[2]) ^ (y + sum) ^ ((y >> 5) + k[3])
	}
	var out [8]byte
	binary.BigEndian.PutUint32(out[0:4], y)
	binary.BigEndian.PutUint32(out[4:8], z)
	return out
}

func teaPacket(data, key []byte) []byte {
	pad := (8 - (len(data)+10)%8) % 8
	plain := make([]byte, 0, 1+pad+2+len(data)+7)
	plain = append(plain, (randBytes(1)[0]&0xF8)|byte(pad))
	plain = append(plain, randBytes(pad)...)
	plain = append(plain, randBytes(2)...)
	plain = append(plain, data...)
	plain = append(plain, make([]byte, 7)...)
	out := make([]byte, 0, len(plain))
	pp := make([]byte, 8)
	pc := make([]byte, 8)
	for off := 0; off < len(plain); off += 8 {
		mixed := make([]byte, 8)
		for i := 0; i < 8; i++ {
			mixed[i] = plain[off+i] ^ pc[i]
		}
		enc := teaBlock(mixed, key)
		cipher := make([]byte, 8)
		for i := 0; i < 8; i++ {
			cipher[i] = enc[i] ^ pp[i]
		}
		out = append(out, cipher...)
		pp, pc = mixed, cipher
	}
	return out
}

func lp(s string) []byte {
	b := []byte(s)
	out := make([]byte, 2+len(b))
	binary.BigEndian.PutUint16(out[:2], uint16(len(b)))
	copy(out[2:], b)
	return out
}

func lpBytes(b []byte) []byte {
	out := make([]byte, 2+len(b))
	binary.BigEndian.PutUint16(out[:2], uint16(len(b)))
	copy(out[2:], b)
	return out
}

func checksum(buf []byte) uint32 {
	var v uint32
	for _, b := range buf {
		v = (131*v + uint32(b)) & 0x7fffffff
	}
	return v
}

func be32(v uint32) []byte {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return b[:]
}

func tail5(v string) string {
	if len(v) >= 5 {
		return v[len(v)-5:]
	}
	return ""
}

func ckGuard(ts int64, guid string) string {
	body := append([]byte{}, be32(uint32(ts))...)
	body = append(body, lp(tail5(guid))...)
	body = append(body, lp(tail5("null"))...)
	body = append(body, lp(tail5("null"))...)
	body = append(body, lp("-1")...)
	plain := lpBytes(body)
	enc := teaPacket(plain, ckGTEA)
	enc = append(enc, be32(checksum(plain))...)
	for i := range enc {
		enc[i] ^= ckGXOR[i&7]
	}
	return strings.ToUpper(hex.EncodeToString(enc))
}

// GenerateCKey creates a signed cKey for bkliveinfo.
func GenerateCKey(channelID int) CKey {
	ts := nowTime().Unix()
	guid := hex.EncodeToString(randBytes(16))
	guard := ckGuard(ts, guid)
	uid := strings.ToUpper(hex.EncodeToString(randBytes(4)))
	prefix := mustHex("0000004200000004000004d2")
	body := append([]byte{}, prefix...)
	body = append(body, be32(ckPlatform)...)
	body = append(body, be32(0)...)
	body = append(body, be32(uint32(ts))...)
	for _, s := range []string{
		"dcgh", "_zj1A5Gh6QYcxWjIUGos2w==", ckAppVer, fmt.Sprintf("%d", channelID), guid,
	} {
		body = append(body, lp(s)...)
	}
	body = append(body, be32(1)...)
	body = append(body, be32(1)...)
	body = append(body, lp(uid)...)
	for _, s := range []string{
		"nil", "57eab0c4-2c58-44c6-8ae9-dd2757525dc5", "nil", "v0.1.000",
		"com.cctv.yangshipin.app.iphone", fmt.Sprintf("%d", ckPlatform), "ex_json_bus", "ex_json_vs", guard,
	} {
		body = append(body, lp(s)...)
	}
	pkt := append([]byte{byte(len(body) >> 8), byte(len(body))}, body...)
	copy(pkt[18:22], be32(checksum(pkt)))
	enc := teaPacket(pkt, ckTEA)
	enc = append(enc, be32(checksum(pkt))...)
	for i := range enc {
		enc[i] ^= ckXOR[i&15]
	}
	b64 := strings.NewReplacer("+", "_", "/", "-").Replace(base64.RawStdEncoding.EncodeToString(enc))
	flow := strings.ToUpper(hex.EncodeToString(randBytes(16))) + fmt.Sprintf("_%d", ckPlatform)
	return CKey{CKey: "--01" + b64, GUID: guid, TS: ts, FlowID: flow}
}

package cctv

import "strings"

// Channel is one Yangshipin live channel entry.
type Channel struct {
	Slug, Name, Group       string
	ContentID, LiveID, Defn string
}

// Catalog is the 64-channel Yangshipin catalog used by the gateway.
var Catalog = []Channel{
	{Slug: "cctv1", Name: "CCTV-1 综合", Group: "央视", ContentID: "2024078201", LiveID: "600001859", Defn: "fhd"},
	{Slug: "cctv2", Name: "CCTV-2 财经", Group: "央视", ContentID: "2024075401", LiveID: "600001800", Defn: "fhd"},
	{Slug: "cctv3", Name: "CCTV-3 综艺", Group: "央视", ContentID: "2024068501", LiveID: "600001801", Defn: "fhd"},
	{Slug: "cctv4", Name: "CCTV-4 中文国际", Group: "央视", ContentID: "2029797101", LiveID: "600001814", Defn: "fhd"},
	{Slug: "cctv5", Name: "CCTV-5 体育", Group: "央视", ContentID: "2024078401", LiveID: "600001818", Defn: "fhd"},
	{Slug: "cctv5p", Name: "CCTV-5+ 体育赛事", Group: "央视", ContentID: "2024078001", LiveID: "600001817", Defn: "fhd"},
	{Slug: "cctv6", Name: "CCTV-6 电影", Group: "央视", ContentID: "2013693901", LiveID: "600108442", Defn: "fhd"},
	{Slug: "cctv7", Name: "CCTV-7 国防军事", Group: "央视", ContentID: "2024072001", LiveID: "600004092", Defn: "fhd"},
	{Slug: "cctv8", Name: "CCTV-8 电视剧", Group: "央视", ContentID: "2029793001", LiveID: "600001803", Defn: "fhd"},
	{Slug: "cctv9", Name: "CCTV-9 纪录", Group: "央视", ContentID: "2024078601", LiveID: "600004078", Defn: "fhd"},
	{Slug: "cctv10", Name: "CCTV-10 科教", Group: "央视", ContentID: "2024078701", LiveID: "600001805", Defn: "fhd"},
	{Slug: "cctv11", Name: "CCTV-11 戏曲", Group: "央视", ContentID: "2027248701", LiveID: "600001806", Defn: "fhd"},
	{Slug: "cctv12", Name: "CCTV-12 社会与法", Group: "央视", ContentID: "2027248801", LiveID: "600001807", Defn: "fhd"},
	{Slug: "cctv13", Name: "CCTV-13 新闻", Group: "央视", ContentID: "2029797201", LiveID: "600001811", Defn: "fhd"},
	{Slug: "cctv14", Name: "CCTV-14 少儿", Group: "央视", ContentID: "2027248901", LiveID: "600001809", Defn: "fhd"},
	{Slug: "cctv15", Name: "CCTV-15 音乐", Group: "央视", ContentID: "2027249001", LiveID: "600001815", Defn: "fhd"},
	{Slug: "cctv16", Name: "CCTV-16 奥林匹克", Group: "央视", ContentID: "2027249101", LiveID: "600098637", Defn: "fhd"},
	{Slug: "cctv164k", Name: "CCTV-16 4K", Group: "央视", ContentID: "2027249301", LiveID: "600099502", Defn: "fhd"},
	{Slug: "cctv17", Name: "CCTV-17 农业农村", Group: "央视", ContentID: "2027249401", LiveID: "600001810", Defn: "fhd"},
	{Slug: "cctv4k", Name: "CCTV-4K 超高清", Group: "央视", ContentID: "2029810301", LiveID: "600002264", Defn: "fhd"},
	{Slug: "cctv8k", Name: "CCTV-8K 超高清", Group: "央视", ContentID: "2026774101", LiveID: "600156816", Defn: "fhd"},
	{Slug: "cgtn", Name: "CGTN", Group: "央视", ContentID: "2024181701", LiveID: "600014550", Defn: "fhd"},
	{Slug: "cgtnfr", Name: "CGTN 法语", Group: "央视", ContentID: "2024181801", LiveID: "600084704", Defn: "fhd"},
	{Slug: "cgtnru", Name: "CGTN 俄语", Group: "央视", ContentID: "2024181901", LiveID: "600084758", Defn: "fhd"},
	{Slug: "cgtnar", Name: "CGTN 阿拉伯语", Group: "央视", ContentID: "2024182001", LiveID: "600084782", Defn: "fhd"},
	{Slug: "cgtnes", Name: "CGTN 西班牙语", Group: "央视", ContentID: "2024182101", LiveID: "600084744", Defn: "fhd"},
	{Slug: "cgtndoc", Name: "CGTN 纪录", Group: "央视", ContentID: "2024182301", LiveID: "600084781", Defn: "fhd"},
	{Slug: "cctvfyjc", Name: "CCTV 风云剧场", Group: "央视", ContentID: "2025637102", LiveID: "600099658", Defn: "shd"},
	{Slug: "cctvdyjc", Name: "CCTV 第一剧场", Group: "央视", ContentID: "2026874202", LiveID: "600099655", Defn: "shd"},
	{Slug: "cctvhjjc", Name: "CCTV 怀旧剧场", Group: "央视", ContentID: "2026874302", LiveID: "600099620", Defn: "shd"},
	{Slug: "bjws", Name: "北京卫视", Group: "卫视", ContentID: "2024052703", LiveID: "600002309", Defn: "fhd"},
	{Slug: "jsws", Name: "江苏卫视", Group: "卫视", ContentID: "2024171103", LiveID: "600002521", Defn: "fhd"},
	{Slug: "dfws", Name: "东方卫视", Group: "卫视", ContentID: "2024054503", LiveID: "600002483", Defn: "fhd"},
	{Slug: "zjws", Name: "浙江卫视", Group: "卫视", ContentID: "2024054703", LiveID: "600002520", Defn: "fhd"},
	{Slug: "hnws", Name: "湖南卫视", Group: "卫视", ContentID: "2024054803", LiveID: "600002475", Defn: "fhd"},
	{Slug: "hbws", Name: "湖北卫视", Group: "卫视", ContentID: "2024171203", LiveID: "600002508", Defn: "fhd"},
	{Slug: "gdws", Name: "广东卫视", Group: "卫视", ContentID: "2024060903", LiveID: "600002485", Defn: "fhd"},
	{Slug: "gxws", Name: "广西卫视", Group: "卫视", ContentID: "2024060703", LiveID: "600002509", Defn: "fhd"},
	{Slug: "hljws", Name: "黑龙江卫视", Group: "卫视", ContentID: "2029797003", LiveID: "600002498", Defn: "fhd"},
	{Slug: "hainanws", Name: "海南卫视", Group: "卫视", ContentID: "2024055603", LiveID: "600002506", Defn: "fhd"},
	{Slug: "cqws", Name: "重庆卫视", Group: "卫视", ContentID: "2024061103", LiveID: "600002531", Defn: "fhd"},
	{Slug: "szws", Name: "深圳卫视", Group: "卫视", ContentID: "2024061303", LiveID: "600002481", Defn: "fhd"},
	{Slug: "scws", Name: "四川卫视", Group: "卫视", ContentID: "2024061403", LiveID: "600002516", Defn: "fhd"},
	{Slug: "henanws", Name: "河南卫视", Group: "卫视", ContentID: "2029797303", LiveID: "600002525", Defn: "fhd"},
	{Slug: "dnws", Name: "东南卫视", Group: "卫视", ContentID: "2024061503", LiveID: "600002484", Defn: "fhd"},
	{Slug: "gzws", Name: "贵州卫视", Group: "卫视", ContentID: "2024061603", LiveID: "600002490", Defn: "fhd"},
	{Slug: "jxws", Name: "江西卫视", Group: "卫视", ContentID: "2024061703", LiveID: "600002503", Defn: "fhd"},
	{Slug: "lnws", Name: "辽宁卫视", Group: "卫视", ContentID: "2024171303", LiveID: "600002505", Defn: "fhd"},
	{Slug: "ahws", Name: "安徽卫视", Group: "卫视", ContentID: "2024171403", LiveID: "600002532", Defn: "fhd"},
	{Slug: "hebws", Name: "河北卫视", Group: "卫视", ContentID: "2024171503", LiveID: "600002493", Defn: "fhd"},
	{Slug: "sdws", Name: "山东卫视", Group: "卫视", ContentID: "2029787903", LiveID: "600002513", Defn: "fhd"},
	{Slug: "tjws", Name: "天津卫视", Group: "卫视", ContentID: "2019927003", LiveID: "600152137", Defn: "fhd"},
	{Slug: "jlws", Name: "吉林卫视", Group: "卫视", ContentID: "2025561503", LiveID: "600190405", Defn: "fhd"},
	{Slug: "saxws", Name: "陕西卫视", Group: "卫视", ContentID: "2029795103", LiveID: "600190400", Defn: "fhd"},
	{Slug: "nxws", Name: "宁夏卫视", Group: "卫视", ContentID: "2025608503", LiveID: "600190737", Defn: "fhd"},
	{Slug: "nmgws", Name: "内蒙古卫视", Group: "卫视", ContentID: "2025561203", LiveID: "600190401", Defn: "fhd"},
	{Slug: "ynws", Name: "云南卫视", Group: "卫视", ContentID: "2025561303", LiveID: "600190402", Defn: "fhd"},
	{Slug: "shanxiws", Name: "山西卫视", Group: "卫视", ContentID: "2025560803", LiveID: "600190407", Defn: "fhd"},
	{Slug: "gsws", Name: "甘肃卫视", Group: "卫视", ContentID: "2025561703", LiveID: "600190408", Defn: "fhd"},
	{Slug: "qhws", Name: "青海卫视", Group: "卫视", ContentID: "2025559103", LiveID: "600190406", Defn: "fhd"},
	{Slug: "xizangws", Name: "西藏卫视", Group: "卫视", ContentID: "2025558003", LiveID: "600190403", Defn: "fhd"},
	{Slug: "xjws", Name: "新疆卫视", Group: "卫视", ContentID: "2050898603", LiveID: "600152138", Defn: "fhd"},
	{Slug: "cetv1", Name: "CETV-1", Group: "央视", ContentID: "2022823801", LiveID: "600171827", Defn: "fhd"},
	{Slug: "guoxue", Name: "国学频道", Group: "央视", ContentID: "2029360403", LiveID: "600213139", Defn: "fhd"},
}

var channelBySlug = func() map[string]*Channel {
	m := make(map[string]*Channel, len(Catalog))
	for i := range Catalog {
		m[Catalog[i].Slug] = &Catalog[i]
	}
	return m
}()

// FindChannel returns a channel by slug.
func FindChannel(slug string) *Channel {
	return channelBySlug[strings.ToLower(strings.TrimSpace(slug))]
}

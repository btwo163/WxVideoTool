package main

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type CapturedItem struct {
	Source  string
	Author  string
	Title   string
	URL     string
	Key     string
	Quality string
	Width   int
	Height  int
	Size    uint64
}

func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case int64:
		return strconv.FormatInt(t, 10)
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

func asInt64(v any) int64 {
	switch t := v.(type) {
	case nil:
		return 0
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		if f, err := t.Float64(); err == nil {
			return int64(f)
		}
	case float64:
		return int64(t)
	case int64:
		return t
	case string:
		if i, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return i
		}
	}
	return 0
}

func replaceQueryParamPreserveOrder(rawURL, key, value string) string {
	if rawURL == "" || value == "" {
		return rawURL
	}
	frag := ""
	base := rawURL
	if idx := strings.IndexByte(rawURL, '#'); idx >= 0 {
		base = rawURL[:idx]
		frag = rawURL[idx:]
	}
	qIdx := strings.IndexByte(base, '?')
	if qIdx < 0 {
		return base + "?" + key + "=" + value + frag
	}
	path := base[:qIdx]
	query := base[qIdx+1:]
	re := regexp.MustCompile(`(^|&)` + regexp.QuoteMeta(key) + `=[^&]*`)
	if re.MatchString(query) {
		replaced := false
		newQuery := re.ReplaceAllStringFunc(query, func(match string) string {
			if replaced {
				return match
			}
			replaced = true
			prefix := ""
			if strings.HasPrefix(match, "&") {
				prefix = "&"
			}
			return prefix + key + "=" + value
		})
		return path + "?" + newQuery + frag
	}
	sep := ""
	if query != "" {
		sep = "&"
	}
	return path + "?" + query + sep + key + "=" + value + frag
}

func buildMediaURL(media map[string]any) (url, quality string, w, h int, size uint64) {
	fullURL := asString(media["fullUrl"])
	if fullURL == "" {
		fullURL = asString(media["full_url"])
	}
	rawURL := asString(media["url"])
	token := asString(media["urlToken"])
	if token == "" {
		token = asString(media["url_token"])
	}
	baseURL := ""
	if rawURL != "" {
		baseURL = rawURL + token
	}
	w = int(asInt64(media["width"]))
	h = int(asInt64(media["height"]))
	size = uint64(maxInt64(0, asInt64(media["fileSize"])))
	if size == 0 {
		size = uint64(maxInt64(0, asInt64(media["file_size"])))
	}

	if strings.HasPrefix(fullURL, "http") {
		return fullURL, "原片(fullUrl)", w, h, size
	}

	if specs, ok := media["spec"].([]any); ok && len(specs) > 0 && baseURL != "" {
		var best map[string]any
		bestBitrate := int64(-1)
		bestIdx := len(specs) + 1
		for idx, spAny := range specs {
			sp, ok := spAny.(map[string]any)
			if !ok {
				continue
			}
			fmtStr := asString(sp["fileFormat"])
			if fmtStr == "" {
				fmtStr = asString(sp["file_format"])
			}
			if fmtStr == "" {
				continue
			}
			br := asInt64(sp["bitRate"])
			if br == 0 {
				br = asInt64(sp["bit_rate"])
			}
			if br > bestBitrate || (br == bestBitrate && idx < bestIdx) {
				bestBitrate = br
				bestIdx = idx
				best = sp
			}
		}
		if best != nil {
			fmtStr := asString(best["fileFormat"])
			if fmtStr == "" {
				fmtStr = asString(best["file_format"])
			}
			if bw := int(asInt64(best["width"])); bw > 0 {
				w = bw
			}
			if bh := int(asInt64(best["height"])); bh > 0 {
				h = bh
			}
			if bs := asInt64(best["fileSize"]); bs > 0 {
				size = uint64(bs)
			} else if bs := asInt64(best["file_size"]); bs > 0 {
				size = uint64(bs)
			}
			return replaceQueryParamPreserveOrder(baseURL, "X-snsvideoflag", fmtStr), fmtStr, w, h, size
		}
	}

	if strings.HasPrefix(baseURL, "http") {
		return baseURL, "默认", w, h, size
	}
	return "", "", w, h, size
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func hasVideoKeywords(s string) bool {
	return strings.Contains(s, "decodeKey") ||
		strings.Contains(s, "decode_key") ||
		strings.Contains(s, "fullUrl") ||
		strings.Contains(s, "videoUrl") ||
		strings.Contains(s, "finder.video.qq.com") ||
		strings.Contains(s, "objectDesc")
}

func extractVideosFromJSONText(raw, source string) []CapturedItem {
	if !hasVideoKeywords(raw) {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil
	}
	var out []CapturedItem
	walkJSON(root, "", "", source, 0, &out)
	return out
}

func walkJSON(node any, titleCtx, authorCtx, source string, depth int, out *[]CapturedItem) {
	if depth > 14 || node == nil {
		return
	}
	switch v := node.(type) {
	case string:
		s := strings.TrimSpace(v)
		if ((strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")) ||
			(strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]"))) && hasVideoKeywords(s) {
			dec := json.NewDecoder(strings.NewReader(s))
			dec.UseNumber()
			var parsed any
			if err := dec.Decode(&parsed); err == nil {
				walkJSON(parsed, titleCtx, authorCtx, source, depth+1, out)
			}
		}
	case map[string]any:
		curAuthor := authorCtx
		curTitle := titleCtx
		if nick := asString(v["nickname"]); nick != "" && curAuthor == "" {
			curAuthor = nick
		}
		if contact, ok := v["contact"].(map[string]any); ok {
			if cn := asString(contact["nickname"]); cn != "" {
				curAuthor = cn
			}
		}
		desc := asString(v["description"])
		if desc == "" {
			desc = asString(v["title"])
		}
		if desc != "" && len([]rune(desc)) <= 300 {
			curTitle = desc
		}

		if mediaList, ok := v["media"].([]any); ok {
			for _, mAny := range mediaList {
				m, ok := mAny.(map[string]any)
				if !ok {
					continue
				}
				u, q, w, h, sz := buildMediaURL(m)
				if u == "" {
					continue
				}
				dk := asString(m["decodeKey"])
				if dk == "" {
					dk = asString(m["decode_key"])
				}
				mtype := asInt64(m["mediaType"])
				if mtype == 2 {
					continue
				}
				if strings.Contains(strings.ToLower(u), "picformat=") && dk == "" && mtype != 4 {
					continue
				}
				title := curTitle
				if title == "" {
					title = asString(m["title"])
				}
				*out = append(*out, CapturedItem{
					Source:  source,
					Author:  curAuthor,
					Title:   title,
					URL:     u,
					Key:     dk,
					Quality: q,
					Width:   w,
					Height:  h,
					Size:    sz,
				})
			}
		}

		for _, pair := range [][2]string{{"h264VideoInfo", "H264"}, {"h265VideoInfo", "H265"}} {
			if vi, ok := v[pair[0]].(map[string]any); ok {
				vu := asString(vi["videoUrl"])
				if vu == "" {
					vu = asString(vi["url"])
				}
				if strings.HasPrefix(vu, "http") {
					dk := asString(vi["decodeKey"])
					if dk == "" {
						dk = asString(vi["decode_key"])
					}
					*out = append(*out, CapturedItem{
						Source:  source,
						Author:  curAuthor,
						Title:   curTitle,
						URL:     vu,
						Key:     dk,
						Quality: pair[1],
						Width:   int(asInt64(vi["width"])),
						Height:  int(asInt64(vi["height"])),
						Size:    uint64(maxInt64(0, asInt64(vi["fileSize"]))),
					})
				}
			}
		}

		if vu := asString(v["videoUrl"]); strings.HasPrefix(vu, "http") {
			dk := asString(v["decodeKey"])
			if dk == "" {
				dk = asString(v["decode_key"])
			}
			*out = append(*out, CapturedItem{
				Source:  source,
				Author:  curAuthor,
				Title:   curTitle,
				URL:     vu,
				Key:     dk,
				Quality: "videoUrl",
			})
		}

		for k, child := range v {
			if k == "media" {
				continue
			}
			walkJSON(child, curTitle, curAuthor, source, depth+1, out)
		}
	case []any:
		for _, child := range v {
			walkJSON(child, titleCtx, authorCtx, source, depth+1, out)
		}
	}
}

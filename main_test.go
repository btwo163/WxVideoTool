package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsaac64MatchesReference(t *testing.T) {
	ks := NewIsaac64(1).Generate(16)
	got := hex.EncodeToString(ks)
	want := "e19ed5d2ca98af2da7a18d07cab39b52"
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestDecryptFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	plain := append([]byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00isomiso2"), bytes.Repeat([]byte("A"), 2000)...)
	seed := uint64(1427443498)
	ks := NewIsaac64(seed).Generate(len(plain))
	enc := make([]byte, len(plain))
	for i := range plain {
		enc[i] = plain[i] ^ ks[i]
	}
	src := filepath.Join(dir, "enc.mp4")
	dst := filepath.Join(dir, "dec.mp4")
	if err := os.WriteFile(src, enc, 0644); err != nil {
		t.Fatal(err)
	}
	if err := DecryptFileTo(src, dst, seed); err != nil {
		t.Fatalf("DecryptFileTo failed: %v", err)
	}
	out, err := os.ReadFile(dst)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, plain) {
		t.Fatal("decrypted bytes mismatch")
	}
}

func TestQueryParamPreserveOrder(t *testing.T) {
	u := "https://finder.video.qq.com/251/20302/stodownload?encfilekey=ABC&a=1&X-snsvideoflag=xWT101&token=XYZ%2F1"
	got := replaceQueryParamPreserveOrder(u, "X-snsvideoflag", "xWT111")
	want := "https://finder.video.qq.com/251/20302/stodownload?encfilekey=ABC&a=1&X-snsvideoflag=xWT111&token=XYZ%2F1"
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestExtractNestedJSBridgeJSON(t *testing.T) {
	inner, _ := json.Marshal(map[string]any{
		"data": map[string]any{
			"object": map[string]any{
				"contact": map[string]any{"nickname": "龙哥聊AI."},
				"objectDesc": map[string]any{
					"description": "demo video",
					"media": []any{
						map[string]any{
							"mediaType": 4,
							"url":       "https://finder.video.qq.com/251/20302/stodownload?a=1",
							"urlToken":  "&t=2",
							"decodeKey": "1315253570",
							"spec": []any{
								map[string]any{"fileFormat": "xWT101", "bitRate": 500, "width": 720, "height": 1280, "fileSize": 100},
								map[string]any{"fileFormat": "xWT111", "bitRate": 2000, "width": 1080, "height": 1920, "fileSize": 15476199},
							},
						},
					},
				},
			},
		},
	})
	outer, _ := json.Marshal(map[string]any{"errCode": 0, "resp": string(inner)})
	items := extractVideosFromJSONText(string(outer), "invoke:finderH5ExtTransfer")
	if len(items) != 1 {
		t.Fatalf("expected 1 item, got %d", len(items))
	}
	it := items[0]
	if it.Author != "龙哥聊AI." || it.Key != "1315253570" || it.Quality != "xWT111" || it.Size != 15476199 {
		t.Fatalf("unexpected item: %+v", it)
	}
	if !strings.Contains(it.URL, "X-snsvideoflag=xWT111") {
		t.Fatalf("expected X-snsvideoflag in %s", it.URL)
	}
}

func TestInjectHookWithNonce(t *testing.T) {
	html := "<html><head><title>t</title></head><body></body></html>"
	out := injectHookIntoHTML(html, "n123")
	if !strings.Contains(out, `<script nonce="n123">`) {
		t.Fatalf("nonce missing in injected HTML")
	}
	if !strings.Contains(out, "WeixinJSBridge") {
		t.Fatalf("hook missing")
	}
}

func TestShareMetaAndCA(t *testing.T) {
	cerPath, cert, key, err := EnsureRootCA()
	if err != nil || cert == nil || key == nil || cerPath == "" {
		t.Fatalf("EnsureRootCA failed: %v", err)
	}
	testURL := os.Getenv("WX_TEST_SHARE_URL")
	if testURL == "" {
		t.Skip("set WX_TEST_SHARE_URL to run live share link check")
	}
	up := DetectUpstreamHTTPProxy(8899)
	meta, err := FetchShareMeta(testURL, "", up)
	if err != nil {
		t.Fatalf("FetchShareMeta failed: %v", err)
	}
	if meta.Author == "" || meta.Desc == "" {
		t.Fatalf("unexpected empty meta: %+v", meta)
	}
}

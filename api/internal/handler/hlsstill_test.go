package handler

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brandon-relentnet/nationcam/api/internal/webhooks"
)

const (
	stillJPEGURL = "https://dot.example/camera"
	stillHLSURL  = "https://stream.example/cam/live.m3u8?ticket=master"
)

// Keep SafeClient's redirect policy. Tests for non-public destinations also
// exercise its real dial control, without making a network connection.
func stubStillClient(t *testing.T, responses map[string]string) *[]string {
	t.Helper()
	oldClient, oldDecode := externalStillClient, decodeFrame
	t.Cleanup(func() { externalStillClient, decodeFrame = oldClient, oldDecode })
	decodeFrame = func(context.Context, io.Reader, bool) ([]byte, error) {
		t.Fatal("unexpected decoder invocation")
		return nil, nil
	}
	var calls []string
	client := webhooks.SafeClient()
	safe := client.Transport
	client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		raw := r.URL.String()
		calls = append(calls, raw)
		if r.URL.Hostname() == "127.0.0.1" || r.URL.Hostname() == "10.0.0.1" {
			return safe.RoundTrip(r)
		}
		body, ok := responses[raw]
		status := http.StatusOK
		header := make(http.Header)
		switch {
		case raw == stillJPEGURL && !ok:
			status = http.StatusForbidden
		case !ok:
			t.Fatalf("unexpected request: %s", raw)
		case body == "redirect":
			status = http.StatusFound
			header.Set("Location", "https://other.example/redirected")
		}
		return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	externalStillClient = client
	return &calls
}

func TestStillForHLSFallback(t *testing.T) {
	f := newProjectionFixture(t)
	const (
		variant = "https://stream.example/low/index.m3u8?v=a%2Fb"
		ts      = "https://media.example/seg.ts?s=a+b&n=3"
		init    = "https://cdn.example/hd/init.mp4?t=1"
		mp4     = "https://cdn.example/seg/2.m4s?t=%2F"
		hd      = "https://cdn.example/hd/video.m3u8"
		ftyp    = "\x00\x00\x00\x18ftypiso6"
	)
	for _, tc := range []struct {
		name                 string
		responses            map[string]string
		wantCalls            []string
		wantMedia            string
		wantMP4              bool
		projection, wantJPEG []byte
	}{
		{
			"working still bypasses HLS",
			map[string]string{stillJPEGURL: string(f.raw)},
			[]string{stillJPEGURL}, "", false, nil, f.legacy,
		},
		{
			"403 relative variant and absolute latest TS",
			map[string]string{
				stillHLSURL: "#EXTM3U\r\n#EXT-X-STREAM-INF:BANDWIDTH=200000\r\n../low/index.m3u8?v=a%2Fb\r\n#EXT-X-STREAM-INF:BANDWIDTH=400000\r\nhigh.m3u8",
				variant:     "#EXTM3U\n#EXTINF:2,\nold.ts\n#EXTINF:2,\n" + ts + "\n#EXT-X-ENDLIST\n",
				ts:          "latest",
			},
			[]string{stillJPEGURL, stillHLSURL, variant, ts}, "latest", false, nil, f.legacy,
		},
		{
			"TS with EXT-X-MAP stays MPEG-TS",
			map[string]string{
				stillHLSURL: "#EXTM3U\n#EXT-X-MAP:URI=\"" + init + "\"\n#EXTINF:2,\n" + ts,
				init:        "\x47ts-init", ts: "latest",
			},
			[]string{stillJPEGURL, stillHLSURL, init, ts}, "\x47ts-initlatest", false, nil, f.legacy,
		},
		{
			"403 absolute variant and relative fMP4 with projection",
			map[string]string{
				stillHLSURL: "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1234\n" + hd,
				hd:          "#EXTM3U\n#EXT-X-MAP:URI=\"old.mp4\"\n#EXTINF:2,\n1.m4s\n#EXT-X-MAP:URI=\"init.mp4?t=1\"\n#EXTINF:2,\n../seg/2.m4s?t=%2F",
				init:        ftyp, mp4: "latest",
			},
			[]string{stillJPEGURL, stillHLSURL, hd, init, mp4}, ftyp + "latest", true, []byte(testProjection), f.dewarped(t),
		},
		{
			"ftyp in a self-contained segment without a map",
			map[string]string{stillHLSURL: "#EXTM3U\n#EXTINF:2,\n" + mp4, mp4: ftyp + "latest"},
			[]string{stillJPEGURL, stillHLSURL, mp4}, ftyp + "latest", true, nil, f.legacy,
		},
		{
			"undecodable still and direct media playlist",
			map[string]string{
				stillJPEGURL: "bad image",
				stillHLSURL:  "#EXTM3U\n#EXTINF:4,\nlast.ts?token=x",
				"https://stream.example/cam/last.ts?token=x": "direct",
			},
			[]string{stillJPEGURL, stillHLSURL, "https://stream.example/cam/last.ts?token=x"}, "direct", false, nil, f.legacy,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := stubStillClient(t, tc.responses)
			if tc.wantMedia != "" {
				decodeFrame = func(ctx context.Context, media io.Reader, fragmented bool) ([]byte, error) {
					until, ok := ctx.Deadline()
					if !ok || time.Until(until) > 10*time.Second {
						t.Fatal("unbounded decoder")
					}
					b, err := io.ReadAll(media)
					if err != nil || string(b) != tc.wantMedia || fragmented != tc.wantMP4 {
						t.Fatalf("media %q, fragmented %t, err %v", b, fragmented, err)
					}
					return f.raw, nil
				}
			}
			got, err := StillFor(t.Context(), nil, stillHLSURL, stillJPEGURL, tc.projection)
			if err != nil || !bytes.Equal(got, tc.wantJPEG) {
				t.Fatalf("expected the same dewarp + watermark as a direct JPEG, got %d bytes, err %v", len(got), err)
			}
			if !slices.Equal(*calls, tc.wantCalls) {
				t.Fatalf("requests %q, want %q", *calls, tc.wantCalls)
			}
		})
	}
}

func TestHLSStillVariantSelection(t *testing.T) {
	for _, tc := range []struct {
		name  string
		attrs []string
		want  string
	}{
		{"lowest peak in the middle", []string{
			"AVERAGE-BANDWIDTH=100,BANDWIDTH=8000000",
			`CODECS="avc1.42001e,mp4a.40.2",BANDWIDTH=900000,RESOLUTION=640x360`,
			"BANDWIDTH=2000000",
		}, "b.m3u8"},
		{"first without bandwidth", []string{"RESOLUTION=1280x720", "AVERAGE-BANDWIDTH=100"}, "a.m3u8"},
		{"known beats unknown", []string{"BANDWIDTH=bad", "BANDWIDTH=400", "BANDWIDTH=0"}, "b.m3u8"},
		{"first wins tie", []string{"BANDWIDTH=200", "BANDWIDTH=200"}, "a.m3u8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := "#EXTM3U\n"
			for i, attrs := range tc.attrs {
				body += "#EXT-X-STREAM-INF:" + attrs + "\n" + string(rune('a'+i)) + ".m3u8\n"
			}
			stubStillClient(t, map[string]string{stillHLSURL: body})
			got, err := readStillPlaylist(t.Context(), externalStillClient, externalHLSPlaylist(stillHLSURL))
			if err != nil || got.variant == nil || got.variant.Path != "/cam/"+tc.want {
				t.Fatalf("got variant %v, err %v, want %s", got.variant, err, tc.want)
			}
		})
	}
}

func TestStillForNonHLS(t *testing.T) {
	for _, src := range []string{"file:///live.m3u8", "rtsp://cam/live.m3u8", "https:///live.m3u8", "https://cam/video.mp4?q=.m3u8", "https://user:pass@cam/live.m3u8"} {
		t.Run(src, func(t *testing.T) {
			calls := stubStillClient(t, nil)
			_, err := StillFor(t.Context(), nil, src, stillJPEGURL, nil)
			if err == nil || err.Error() != "upstream returned 403" || !slices.Equal(*calls, []string{stillJPEGURL}) {
				t.Fatalf("expected only the still failure, got %v, requests %q", err, *calls)
			}
		})
	}
}

func TestHLSStillRejects(t *testing.T) {
	const (
		master  = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=100\n"
		media   = "#EXTM3U\n#EXTINF:2,\n"
		segment = "https://stream.example/cam/x.ts"
		private = "http://127.0.0.1/media?token=secret"
	)
	for _, tc := range []struct {
		name, body, want string
		extra            map[string]string
	}{
		{"invalid", "<html>", "invalid HLS header", nil},
		{"missing segment", media, "missing HLS segment", nil},
		{"untagged", "#EXTM3U\nx.ts", "unexpected HLS URI", nil},
		{"malformed map", "#EXTM3U\n#EXT-X-MAP:URI=oops\n#EXTINF:2,\nx.ts", "map", nil},
		{"encrypted", "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128\n#EXTINF:2,\nx.ts", "unsupported", nil},
		{"range", media + "#EXT-X-BYTERANGE:20@0\nx.ts", "unsupported", nil},
		{"master depth", master + "next", "nested", map[string]string{"https://stream.example/cam/next": master + "too-far"}},
		{"redirect", "redirect", "302", nil},
		{"file variant", master + "file:///local", "invalid HLS URL", nil},
		{"data segment", media + "data:text/plain,abc", "invalid HLS URL", nil},
		{"private variant", master + private, "not a public address", nil},
		{"private map", "#EXTM3U\n#EXT-X-MAP:URI=\"" + private + "\"\n#EXTINF:2,\nx.ts", "not a public address", nil},
		{"private segment", media + "//10.0.0.1/x.ts?token=secret", "not a public address", nil},
		{"oversized playlist", media + "x.ts\n#" + strings.Repeat("a", hlsManifestMaxBytes), "oversized", nil},
		{"oversized segment", media + "x.ts", "oversized", map[string]string{segment: strings.Repeat("b", hlsStillMaxBytes+1)}},
		{"combined limit", "#EXTM3U\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:2,\nx.ts", "oversized", map[string]string{
			"https://stream.example/cam/init.mp4": "init", segment: strings.Repeat("b", hlsStillMaxBytes-3),
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			responses := map[string]string{stillHLSURL: tc.body}
			for u, body := range tc.extra {
				responses[u] = body
			}
			stubStillClient(t, responses)
			_, err := StillFor(t.Context(), nil, stillHLSURL, stillJPEGURL, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("got %v, want %q without tokens", err, tc.want)
			}
		})
	}
}

func TestHLSStillDecoderFailure(t *testing.T) {
	stubStillClient(t, map[string]string{stillHLSURL: "#EXTM3U\n#EXTINF:2,\nx.ts", "https://stream.example/cam/x.ts": "ts"})
	failure := errors.New("decoder failed")
	decodeFrame = func(context.Context, io.Reader, bool) ([]byte, error) { return nil, failure }
	_, err := StillFor(t.Context(), nil, stillHLSURL, stillJPEGURL, nil)
	if !errors.Is(err, failure) || !strings.Contains(err.Error(), "403") {
		t.Fatalf("lost upstream or decoder error: %v", err)
	}
}

func TestFFmpegFrameArgs(t *testing.T) {
	t.Setenv("OPS_API_KEY", "must-not-be-inherited")
	for fragmented, format := range map[bool]string{false: "mpegts", true: "mov"} {
		cmd := ffmpegFrameCommand(t.Context(), fragmented)
		if !slices.Equal(cmd.Env, []string{"PATH=" + os.Getenv("PATH")}) || cmd.WaitDelay != 2*time.Second {
			t.Fatal("ffmpeg must receive only PATH and have a two-second wait delay")
		}
		args := cmd.Args
		for key, want := range map[string]string{
			"-protocol_whitelist": "pipe", "-f": format, "-i": "pipe:0", "-frames:v": "1", "-vcodec": "mjpeg",
		} {
			i := slices.Index(args, key)
			if i < 0 || i+1 >= len(args) || args[i+1] != want {
				t.Fatalf("missing %s %s in %v", key, want, args)
			}
		}
		if slices.Contains(args, "-nostdin") || slices.Index(args, "-protocol_whitelist") > slices.Index(args, "-i") || args[len(args)-1] != "pipe:1" {
			t.Fatalf("expected pipe-only input and output: %v", args)
		}
	}
}

func TestFFmpegStderrBound(t *testing.T) {
	var stderr frameStderr
	for _, data := range []string{"first error", strings.Repeat("x", 2048), "last error"} {
		if n, err := io.WriteString(&stderr, data); err != nil || n != len(data) {
			t.Fatalf("stderr write: %d, %v", n, err)
		}
	}
	if len(stderr) != 1024 || !bytes.HasPrefix(stderr, []byte("first error")) || bytes.Contains(stderr, []byte("last error")) {
		t.Fatal("expected only the first KiB of stderr")
	}
}

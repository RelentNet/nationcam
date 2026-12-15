package handler

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const hlsStillMaxBytes = 8 << 20

var (
	hlsStillSlots     = make(chan struct{}, 4)
	decodeFrame       = ffmpegFrame // replaceable in tests without ffmpeg
	errEmptyStillData = errors.New("empty HLS data")
)

func externalHLSPlaylist(src string) *url.URL {
	u, err := url.Parse(src)
	if err != nil || !stillHTTPURL(u) || !strings.HasSuffix(strings.ToLower(u.Path), ".m3u8") {
		return nil
	}
	return u
}

func stillHTTPURL(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}

// Bound the whole attempt, including the wait for a slot. Acquire before
// fetching so queued callers don't each hold a segment in memory.
func hlsFrameSnapshot(ctx context.Context, client *http.Client, playlist *url.URL, projection []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case hlsStillSlots <- struct{}{}:
		defer func() { <-hlsStillSlots }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	part, err := readStillPlaylist(ctx, client, playlist)
	if err != nil {
		return nil, err
	}
	if part.variant != nil {
		part, err = readStillPlaylist(ctx, client, part.variant)
		if err != nil {
			return nil, err
		}
		if part.variant != nil {
			return nil, errors.New("nested HLS master playlist")
		}
	}

	var init []byte
	if part.init != nil {
		init, err = fetchStillPart(ctx, client, part.init, hlsStillMaxBytes)
		if err != nil {
			return nil, fmt.Errorf("init segment: %w", err)
		}
	}
	segment, err := fetchStillPart(ctx, client, part.segment, hlsStillMaxBytes-len(init))
	if err != nil {
		return nil, fmt.Errorf("media segment: %w", err)
	}
	// EXT-X-MAP can also carry TS initialization data. Inspect the first
	// bytes fed to the decoder, regardless of filenames or playlist tags.
	header := init
	if len(header) == 0 {
		header = segment
	}
	mp4 := len(header) >= 8 && string(header[4:8]) == "ftyp"
	frame, err := decodeFrame(ctx, io.MultiReader(bytes.NewReader(init), bytes.NewReader(segment)), mp4)
	if err != nil {
		return nil, fmt.Errorf("decode frame: %w", err)
	}
	return brandStill(bytes.NewReader(frame), projection)
}

// The same SafeClient must make every request, even for absolute references
// to another host. Don't include signed URLs in errors logged by callers.
func fetchStillPart(ctx context.Context, client *http.Client, u *url.URL, limit int) ([]byte, error) {
	if !stillHTTPURL(u) {
		return nil, errors.New("invalid HLS URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, errors.New("invalid HLS request")
	}
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			return nil, ue.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("upstream returned %d", resp.StatusCode)
	}
	return readStillBytes(resp.Body, limit)
}

func readStillBytes(r io.Reader, limit int) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, errEmptyStillData
	}
	if len(b) > limit {
		return nil, errors.New("oversized HLS data")
	}
	return b, nil
}

// A master selects its lowest-bandwidth variant to fit the segment budget,
// or the first if no rates are given. A media playlist selects its last
// complete segment and the initialization section in force for that segment.
type stillPlaylist struct {
	variant, init, segment *url.URL
}

// Ignore AVERAGE-BANDWIDTH and commas inside quoted attributes like CODECS.
// Zero means the variant has no usable peak bandwidth.
func stillBandwidth(attrs string) uint64 {
	for attrs != "" {
		name, value, ok := strings.Cut(attrs, "=")
		if !ok {
			break
		}
		if strings.HasPrefix(value, `"`) {
			_, value, _ = strings.Cut(value[1:], `"`)
		}
		var field string
		field, attrs, _ = strings.Cut(value, ",")
		if strings.TrimSpace(name) == "BANDWIDTH" {
			if n, err := strconv.ParseUint(strings.TrimSpace(field), 10, 64); err == nil {
				return n
			}
		}
	}
	return 0
}

func readStillPlaylist(ctx context.Context, client *http.Client, base *url.URL) (stillPlaylist, error) {
	body, err := fetchStillPart(ctx, client, base, hlsManifestMaxBytes)
	if err != nil {
		return stillPlaylist{}, fmt.Errorf("playlist: %w", err)
	}
	header, rest, _ := strings.Cut(string(body), "\n")
	if strings.TrimSpace(header) != "#EXTM3U" {
		return stillPlaylist{}, errors.New("invalid HLS header")
	}
	// Resolve only selected URIs. A long variant URL must not be expanded
	// once for every entry in a large media playlist.
	var init, segmentInit, segment string
	var selected string
	var bandwidth, lowest uint64
	var variant, media bool
	for line := range strings.Lines(rest) {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			variant = true
			bandwidth = stillBandwidth(strings.TrimPrefix(line, "#EXT-X-STREAM-INF:"))
		case strings.HasPrefix(line, "#EXTINF:"):
			media = true
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			_, attr, found := strings.Cut(line, `URI="`)
			raw, _, closed := strings.Cut(attr, `"`)
			if !found || !closed || raw == "" || strings.Contains(line, "BYTERANGE=") {
				return stillPlaylist{}, errors.New("invalid or unsupported HLS map")
			}
			init = raw
		case strings.HasPrefix(line, "#EXT-X-KEY:"), strings.HasPrefix(line, "#EXT-X-BYTERANGE:"):
			return stillPlaylist{}, errors.New("encrypted or byte-range HLS is unsupported")
		case line == "" || strings.HasPrefix(line, "#"):
			continue
		default:
			if variant && !media && segment == "" {
				if selected == "" || (bandwidth > 0 && (lowest == 0 || bandwidth < lowest)) {
					selected, lowest = line, bandwidth
				}
				variant = false
				continue
			}
			if !media || variant || selected != "" {
				return stillPlaylist{}, errors.New("unexpected HLS URI")
			}
			segment, segmentInit = line, init
			media = false
		}
	}
	if selected != "" && !variant && !media {
		u, err := base.Parse(selected)
		if err != nil {
			return stillPlaylist{}, errors.New("invalid HLS variant URL")
		}
		return stillPlaylist{variant: u}, nil
	}
	if segment == "" || variant || media {
		return stillPlaylist{}, errors.New("missing HLS segment")
	}
	var result stillPlaylist
	result.segment, err = base.Parse(segment)
	if err != nil {
		return stillPlaylist{}, errors.New("invalid HLS segment URL")
	}
	if segmentInit != "" {
		result.init, err = base.Parse(segmentInit)
		if err != nil {
			return stillPlaylist{}, errors.New("invalid HLS map URL")
		}
	}
	return result, nil
}

// Force a media demuxer so even a playlist disguised as a segment cannot
// trigger playlist handling. The only permitted input protocol is pipe.
func ffmpegFrameCommand(ctx context.Context, fragmentedMP4 bool) *exec.Cmd {
	format := "mpegts"
	if fragmentedMP4 {
		format = "mov"
	}
	cmd := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner", "-loglevel", "error", "-filter_threads", "1",
		"-protocol_whitelist", "pipe", "-f", format, "-threads", "1", "-max_pixels", "9437184",
		"-i", "pipe:0", "-map", "0:v:0", "-frames:v", "1",
		"-f", "image2pipe", "-vcodec", "mjpeg", "-threads", "1", "-q:v", "3", "pipe:1",
	)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	cmd.WaitDelay = 2 * time.Second
	return cmd
}

// Drain all stderr to avoid blocking ffmpeg, retaining only the first KiB.
type frameStderr []byte

func (s *frameStderr) Write(p []byte) (int, error) {
	*s = append(*s, p[:min(len(p), 1024-len(*s))]...)
	return len(p), nil
}

func ffmpegFrame(ctx context.Context, media io.Reader, fragmentedMP4 bool) ([]byte, error) {
	cmd := ffmpegFrameCommand(ctx, fragmentedMP4)
	cmd.Stdin = media
	var stderr frameStderr
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	frame, readErr := readStillBytes(out, hlsStillMaxBytes)
	// Empty stdout usually means a decoder failure. Let it finish reporting
	// the cause. For oversized output, stop it and preserve the limit error.
	stop := readErr != nil && readErr != errEmptyStillData
	if stop {
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if err == nil || stop {
		err = readErr
	}
	if err != nil {
		if detail := strings.TrimSpace(string(stderr)); detail != "" {
			return nil, fmt.Errorf("%w: %q", err, detail)
		}
		return nil, err
	}
	return frame, nil
}

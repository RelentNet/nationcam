package handler

import (
	"context"

	"github.com/brandon-relentnet/nationcam/api/internal/apiv1"
	"github.com/brandon-relentnet/nationcam/api/internal/restreamer"
)

// restreamerStreams is Restreamer as /api/v1 drives it: the same process
// config, commands and delete the /me routes use, so a camera made through
// either is identical.
type restreamerStreams struct{ rc *restreamer.Client }

// v1Streams returns nil (no streaming server) when Restreamer is not
// configured, as an untyped nil so apiv1's nil check holds.
func v1Streams(rc *restreamer.Client) apiv1.Streams {
	if rc == nil {
		return nil
	}
	return restreamerStreams{rc}
}

func (s restreamerStreams) Create(ctx context.Context, name, rtspURL string) (string, string, error) {
	id, err := createIngestStream(ctx, s.rc, name, rtspURL)
	if err != nil {
		return "", "", err
	}
	return id, s.rc.HLSURL(id), nil
}

func (s restreamerStreams) Command(ctx context.Context, streamID, command string) error {
	return s.rc.CommandProcess(ctx, restreamer.IngestProcessID(streamID), command)
}

func (s restreamerStreams) Delete(ctx context.Context, streamID string) error {
	return deleteIngestStream(ctx, s.rc, streamID)
}

package ytdlp

import (
	"fmt"
	"io"
	"log/slog"
	"os/exec"

	"github.com/rroy-ar/ytm-wmp/internal/audio" // want layering
	"github.com/rroy-ar/ytm-wmp/internal/executil"
	"github.com/rroy-ar/ytm-wmp/internal/model"
)

var _ audio.Source

func Resolve(id string) (model.StreamInfo, error) {
	_ = exec.Command("yt-dlp", id) // want subprocess
	info := model.StreamInfo{}
	slog.Debug("resolved", "id", id, "url", executil.RedactURLQueries(info.URL))
	slog.Debug("resolved", "id", id, "url", info.URL) // want no-secret-logs
	slog.Debug("resolved", "info", info)              // want no-secret-logs
	streamURL := info.URL
	_, _ = fmt.Fprintf(io.Discard, "url=%s", streamURL) // want no-secret-logs
	return info, fmt.Errorf("opening %s", streamURL)    // want no-secret-logs
}

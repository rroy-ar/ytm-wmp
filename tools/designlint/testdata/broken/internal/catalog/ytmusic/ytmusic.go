package ytmusic

import (
	"net/http"

	"github.com/rroy-ar/ytm-wmp/internal/playback" // want layering
)

var _ playback.Snapshot

func request(req *http.Request) {
	req.Header.Set("User-Agent", "test")
	req.Header.Set("Authorization", "token") // want no-account
	req.AddCookie(&http.Cookie{})            // want no-account
}

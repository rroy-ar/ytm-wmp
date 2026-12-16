package artwork

import (
	"io"
	"net/http"
	"os"

	"github.com/rroy-ar/ytm-wmp/internal/store"
)

func Fetch(path, url string) error {
	resp, err := http.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20)); err != nil {
		return err
	}
	raw, err := io.ReadAll(resp.Body) // want bounded-read
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, raw, 0o600); err != nil { // want atomic-write
		return err
	}
	return store.AtomicWriteFile(path, raw)
}

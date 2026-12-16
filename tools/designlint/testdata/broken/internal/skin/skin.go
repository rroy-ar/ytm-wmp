package skin

import (
	"os"

	"github.com/hajimehoshi/ebiten/v2" // want layering dependencies
)

type Skin struct{ Sheet *ebiten.Image }

func Open(path string) ([]byte, error) {
	return os.ReadFile(path) // want bounded-read
}

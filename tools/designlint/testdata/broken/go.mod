// A module that breaks every rule of designlint, with stubs in place of the
// third-party modules. The path has to match the real one.
module github.com/rroy-ar/ytm-wmp

go 1.27.3

require (
	github.com/gopxl/beep v0.0.0
	github.com/hajimehoshi/ebiten/v2 v2.0.0
)

replace (
	github.com/gopxl/beep => ./stubs/beep
	github.com/hajimehoshi/ebiten/v2 => ./stubs/ebiten
)

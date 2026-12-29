// Package ui connects FreeType settings and mascot views to mygo controls.
// Adapted from FreeFolio internal/chrome/ui (MIT). See third_party/NOTICE.md.
package ui

import (
	"math"

	s "github.com/egoist/mygo/style"
	n "github.com/egoist/mygo/ui"
)

type (
	Align                 = s.Alignment
	Animation             = n.Animation
	Bitmap                = n.Bitmap
	Color                 = s.Color
	Content               = n.Content
	Cursor                = s.CursorShape
	FocusOptions          = n.FocusOptions
	ImageOptions          = n.ImageOptions
	Key                   = n.Key
	Modifiers             = n.Modifiers
	Path                  = n.Path
	Point                 = n.Point
	Preferences           = n.Preferences
	Rect                  = n.Rect
	SVG                   = n.SVG
	TesterOptions         = n.TesterOptions
	TextKey               = n.TextKey
	Theme                 = n.Theme
	TitleBar              = n.TitleBar
	ImageSource           = n.ImageSource
	ScrollIntoViewOptions = n.ScrollIntoViewOptions
)

const (
	Alt             = n.Alt
	Center          = s.Center
	Ctrl            = n.Ctrl
	CursorPointer   = s.CursorPointer
	End             = s.End
	Key0            = n.Key0
	Key9            = n.Key9
	KeyA            = n.KeyA
	KeyBackquote    = n.KeyBackquote
	KeyBackslash    = n.KeyBackslash
	KeyBackspace    = n.KeyBackspace
	KeyBracketLeft  = n.KeyBracketLeft
	KeyBracketRight = n.KeyBracketRight
	KeyComma        = n.KeyComma
	KeyDelete       = n.KeyDelete
	KeyDown         = n.KeyDown
	KeyE            = n.KeyE
	KeyEnd          = n.KeyEnd
	KeyEnter        = n.KeyEnter
	KeyEqual        = n.KeyEqual
	KeyEscape       = n.KeyEscape
	KeyF            = n.KeyF
	KeyF1           = n.KeyF1
	KeyF10          = n.KeyF10
	KeyF12          = n.KeyF12
	KeyF4           = n.KeyF4
	KeyF8           = n.KeyF8
	KeyHome         = n.KeyHome
	KeyK            = n.KeyK
	KeyLeft         = n.KeyLeft
	KeyMinus        = n.KeyMinus
	KeyPageDown     = n.KeyPageDown
	KeyPageUp       = n.KeyPageUp
	KeyPeriod       = n.KeyPeriod
	KeyQuote        = n.KeyQuote
	KeyRight        = n.KeyRight
	KeySemicolon    = n.KeySemicolon
	KeySlash        = n.KeySlash
	KeySpace        = n.KeySpace
	KeyTab          = n.KeyTab
	KeyUnknown      = n.KeyUnknown
	KeyUp           = n.KeyUp
	KeyZ            = n.KeyZ
	RightToLeft     = n.RightToLeft
	Shift           = n.Shift
	SpaceBetween    = s.SpaceBetween
	Start           = s.Start
	Stretch         = s.Stretch
	Super           = n.Super
)

var (
	Auto         = float32(math.Inf(1))
	Cmd          = n.Cmd
	DarkTheme    = n.DarkTheme
	FontFamilies = n.FontFamilies
	Hex          = s.Hex
	LightTheme   = n.LightTheme
	MustParseSVG = n.MustParseSVG
	NewBitmap    = n.NewBitmap
	RGB          = s.RGB
	RGBA         = s.RGBA
	RegisterFont = n.RegisterFont
	Transparent  = s.Transparent
)

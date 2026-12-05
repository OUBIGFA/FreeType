package mascot

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNativeSceneInputPrivacySleepAndWake(t *testing.T) {
	start := time.Unix(100, 0)
	s := NewNativeScene(DefaultSettings(), nil, start)
	s.Input(CatInput{Kind: "keyDown", Code: "KeyA"}, start)
	s.Advance(start.Add(100 * time.Millisecond))
	if s.State() != "typing" || len(s.labels) == 0 || s.labels[0].text != "A" {
		t.Fatalf("key did not produce a typing pose and label: %s %+v", s.State(), s.labels)
	}
	settings := DefaultSettings()
	settings.PrivacyMode = true
	s.Apply(settings, nil)
	if len(s.labels) != 0 {
		t.Fatal("entering privacy mode must remove existing labels")
	}
	s.Input(CatInput{Kind: "privacyTap", Side: "Left"}, start.Add(time.Second))
	s.Advance(start.Add(1100 * time.Millisecond))
	if len(s.labels) != 0 || s.State() != "typing" {
		t.Fatal("privacy tap must animate without exposing a key")
	}
	s.Action("sleep", start.Add(2*time.Second))
	s.Advance(start.Add(3 * time.Second))
	if s.State() != "sleeping" {
		t.Fatal("sleep action did not sleep")
	}
	s.Input(CatInput{Kind: "mouseWheel", Delta: 120}, start.Add(4*time.Second))
	s.Advance(start.Add(4100 * time.Millisecond))
	if s.State() != "mouse" {
		t.Fatal("wheel must wake the cat")
	}
}

func TestNativeSceneDrawsLiveModel(t *testing.T) {
	start := time.Unix(100, 0)
	s := NewNativeScene(DefaultSettings(), nil, start)
	frame := s.renderForTest(396, 288, start.Add(time.Second))
	painted := 0
	for i := 3; i < len(frame.Pix); i += 4 {
		if frame.Pix[i] != 0 {
			painted++
		}
	}
	if painted < 8000 || painted > 40000 {
		t.Fatalf("unexpected mascot silhouette: %d pixels", painted)
	}
	if dir := os.Getenv("FREETYPE_MASCOT_SNAPSHOTS"); dir != "" {
		f, err := os.Create(filepath.Join(dir, "native-model.png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, frame); err != nil {
			t.Fatal(err)
		}
	}
}

func BenchmarkNativeSceneFrame(b *testing.B) {
	start := time.Unix(100, 0)
	s := NewNativeScene(DefaultSettings(), nil, start)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.renderForTest(396, 288, start.Add(time.Duration(i)*33*time.Millisecond))
	}
}

func TestNativeSceneCoatDataAndStuckKeyRelease(t *testing.T) {
	s := NewNativeScene(DefaultSettings(), nil, time.Unix(100, 0))
	s.Input(CatInput{Kind: "keyDown", Code: "KeyF"}, time.Unix(100, 0))
	s.Advance(time.Unix(102, 0))
	if len(s.down) != 0 {
		t.Fatal("missing key-up left a paw held")
	}
	cat := DefaultCustomCat()
	cat.ID = "mine"
	cat.Eye2 = "#0088ff"
	cat.Spots = []CatSpot{{Part: "head", X: .25, Y: .5, RX: .2, RY: .2, Color: "#ff0000", Opacity: 1}}
	settings := DefaultSettings()
	settings.Coat = "mine"
	s.Apply(settings, []CustomCat{cat})
	if s.coat.Eye2 != "#0088ff" || len(s.coat.Spots) != 1 {
		t.Fatal("custom coat lost its second eye or marking")
	}
	for _, layout := range []string{"65", "98", "104"} {
		settings.KeyboardLayout = layout
		s.Apply(settings, []CustomCat{cat})
		if _, ok := s.keyIndex["KeyA"]; !ok {
			t.Fatalf("%s lost the letter keys", layout)
		}
	}
}

func TestNativeSceneReleasesLostMouseUpAndPausesHiddenInput(t *testing.T) {
	start := time.Unix(100, 0)
	view := NewNativeView(DefaultSettings(), nil, "", start)
	view.Input(CatInput{Kind: "mouseDown", Button: "Left"}, start)
	view.Scene.Advance(start.Add(2 * time.Second))
	if view.Scene.mouseDown {
		t.Fatal("lost mouse-up left the mouse pressed")
	}
	view.SetVisible(false, start.Add(3*time.Second))
	view.Input(CatInput{Kind: "keyDown", Code: "KeyA"}, start.Add(3*time.Second))
	view.SetVisible(true, start.Add(4*time.Second))
	view.Scene.Advance(start.Add(4100 * time.Millisecond))
	if len(view.Scene.labels) > 0 {
		t.Fatal("replayed stale input after hidden interval")
	}
	view.SetVisible(false, start.Add(5*time.Second))
	view.Input(CatInput{Kind: "keyDown", Code: "KeyB"}, start.Add(5*time.Second))
	view.SetVisible(true, start.Add(5100*time.Millisecond))
	view.Scene.Advance(start.Add(5200 * time.Millisecond))
	if len(view.Scene.labels) != 1 || view.Scene.labels[0].text != "B" {
		t.Fatal("candidate reveal lost its recent key")
	}
}

func (s *NativeScene) renderForTest(width, height int, now time.Time) *image.NRGBA {
	s.Advance(now)
	return rasterNative(image.Pt(width, height), s.model(width, height), s.texture)
}

package cover

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"testing"
)

// noisy is a picture that does not compress, so its size is honest.
func noisy(w, h int, alpha uint8) *image.NRGBA {
	rng := rand.New(rand.NewSource(1))
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for i := range img.Pix {
		img.Pix[i] = uint8(rng.Intn(256))
		if i%4 == 3 {
			img.Pix[i] = 255
		}
	}
	img.SetNRGBA(0, 0, color.NRGBA{A: alpha})
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestGetCardSendsASmallCopyAndKeepsTheOriginal(t *testing.T) {
	ctx := context.Background()
	body := encodePNG(t, noisy(1200, 300, 255))
	store := newStore(t, &fakeFetcher{body: body, kind: "image/png"})
	const ref = "https://example.test/big.png"

	card, err := store.GetCard(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	made, err := os.ReadFile(card.Path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(made))
	if err != nil || cfg.Width != cardEdge || cfg.Height != 200 {
		t.Errorf("card is %dx%d (%v), want %dx200", cfg.Width, cfg.Height, err, cardEdge)
	}
	if card.ContentType != "image/jpeg" || card.Size != int64(len(made)) {
		t.Errorf("card = %+v for %d bytes", card, len(made))
	}
	if original, err := store.Get(ctx, ref); err != nil || original.Size != int64(len(body)) {
		t.Errorf("original = %+v (%v), want its %d bytes untouched", original, err, len(body))
	}
	store.Remove(ref)
	if _, err := os.Stat(card.Path); !os.IsNotExist(err) {
		t.Errorf("Remove left the small copy behind: %v", err)
	}
}

// JPEG has no transparency, and a broken picture has no small version: both are
// sent as they are, and the verdict is kept so the work is not repeated.
func TestGetCardFallsBackToTheOriginal(t *testing.T) {
	for name, tc := range map[string]struct {
		body []byte
		kind string
		mark bool
	}{
		"transparent": {encodePNG(t, noisy(1200, 300, 0)), "image/png", true},
		"undecodable": {bytes.Repeat([]byte("x"), cardMinBytes+1), "image/webp", true},
		"animated":    {bytes.Repeat([]byte("x"), cardMinBytes+1), "image/gif", false},
		"small":       {pngBytes, "image/png", false},
	} {
		t.Run(name, func(t *testing.T) {
			store := newStore(t, &fakeFetcher{body: tc.body, kind: tc.kind})
			const ref = "https://example.test/x"
			for range 2 {
				card, err := store.GetCard(context.Background(), ref)
				if err != nil || card.ContentType != tc.kind || card.Size != int64(len(tc.body)) {
					t.Fatalf("GetCard = %+v (%v), want the original", card, err)
				}
			}
			if _, err := os.Stat(cardPath(store.dir, Key(ref))); (err == nil) != tc.mark {
				t.Errorf("verdict kept = %v, want %v", err == nil, tc.mark)
			}
		})
	}
}

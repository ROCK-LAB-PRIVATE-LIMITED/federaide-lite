package tests

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/rock-lab/fedlite/internal/llm"
	"github.com/rock-lab/fedlite/internal/tools"
)

var attachedPNG = regexp.MustCompile(`\[Attached Image: ([^\]]+\.png)\]`)

func TestReadAndAmpersandNormalizeStillImages(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	heic, err := os.ReadFile("testdata/attachment.heic")
	if err != nil {
		t.Fatal(err)
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 2, 1)), nil); err != nil {
		t.Fatal(err)
	}
	// A 24-bit BMP with one padded row containing a single red pixel.
	bmp := []byte{
		'B', 'M', 58, 0, 0, 0, 0, 0, 0, 0, 54, 0, 0, 0,
		40, 0, 0, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0, 24, 0,
		0, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0,
		0, 0, 255, 0,
	}
	for _, tc := range []struct {
		name string
		data []byte
		size image.Point
	}{
		{"photo.HEIC", heic, image.Pt(96, 64)},
		{"photo.jpg", jpg.Bytes(), image.Pt(2, 1)},
		{"photo.bmp", bmp, image.Pt(1, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(dir, tc.name), tc.data, 0o600); err != nil {
				t.Fatal(err)
			}
			read := tools.ReadPath(t.Context(), dir, tc.name, 0, 0, 0, 0, nil)
			prompt := tools.ExpandAmpersandRefsContext(t.Context(), dir, "inspect &"+tc.name, nil)
			for _, output := range []string{read, prompt} {
				images := attachedPNG.FindAllStringSubmatch(output, -1)
				if len(images) != 1 {
					t.Fatalf("expected one PNG: %s", output)
				}
				img := openAttachmentPNG(t, images[0][1])
				if img.Bounds().Size() != tc.size {
					t.Fatalf("size = %v, want %v", img.Bounds().Size(), tc.size)
				}
			}
		})
	}
}

func TestGIFFilesAttachCompositedFrames(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	red := color.NRGBA{R: 255, A: 255}
	blue := color.NRGBA{B: 255, A: 255}
	green := color.NRGBA{G: 255, A: 255}
	palette := color.Palette{color.Transparent, red, blue, green}
	frame := func(rect image.Rectangle, idx uint8) *image.Paletted {
		img := image.NewPaletted(rect, palette)
		img.SetColorIndex(rect.Min.X, rect.Min.Y, idx)
		return img
	}
	animation := &gif.GIF{
		Image: []*image.Paletted{
			frame(image.Rect(0, 0, 3, 1), 1),
			frame(image.Rect(0, 0, 1, 1), 2),
			frame(image.Rect(1, 0, 2, 1), 3),
			frame(image.Rect(2, 0, 3, 1), 2),
		},
		Delay:    []int{10, 10, 10, 10},
		Disposal: []byte{gif.DisposalNone, gif.DisposalPrevious, gif.DisposalBackground, gif.DisposalNone},
	}
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, animation); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "animation.gif"), data.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	read := tools.ReadPath(t.Context(), dir, "animation.gif", 0, 0, 3, 4, nil)
	selected := attachedPNG.FindAllStringSubmatch(read, -1)
	if len(selected) != 2 || !strings.Contains(read, "frames 3-4 of 4") {
		t.Fatalf("unexpected frame range: %s", read)
	}
	third := openAttachmentPNG(t, selected[0][1])
	if color.NRGBAModel.Convert(third.At(0, 0)) != red || color.NRGBAModel.Convert(third.At(1, 0)) != green {
		t.Fatal("frame 3 did not restore the canvas after frame 2")
	}
	fourth := openAttachmentPNG(t, selected[1][1])
	if _, _, _, alpha := fourth.At(1, 0).RGBA(); alpha != 0 || color.NRGBAModel.Convert(fourth.At(2, 0)) != blue {
		t.Fatal("frame 4 did not clear the disposed region")
	}
	prompt := tools.ExpandAmpersandRefsContext(t.Context(), dir, "inspect &animation.gif", nil)
	if images := attachedPNG.FindAllStringSubmatch(prompt, -1); len(images) != 4 {
		t.Fatalf("expected four frames in %s", prompt)
	}
}

func TestVisionMessagesSendPNG(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, image.NewRGBA(image.Rect(0, 0, 4, 2)), nil); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "photo.jpg")
	if err := os.WriteFile(path, jpg.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	inline := fmt.Sprintf("[ImageBase64: data:image/jpeg;base64,%s]", base64.StdEncoding.EncodeToString(jpg.Bytes()))
	client := llm.NewClient(nil, nil)
	messages := client.PreprocessMessages(t.Context(), []llm.Message{
		{Role: llm.RoleUser, Content: "Inspect [Attached Image: photo.jpg] and " + inline},
		{Role: llm.RoleTool, Content: inline, Name: "read"},
	}, true, dir)
	count := 0
	for _, msg := range messages {
		for _, part := range msg.Parts {
			if part.Type != "image_url" {
				continue
			}
			count++
			raw, ok := strings.CutPrefix(part.ImageURL.URL, "data:image/png;base64,")
			if !ok {
				t.Fatal("attachment was sent with a non-PNG MIME type")
			}
			decoder := base64.NewDecoder(base64.StdEncoding, strings.NewReader(raw))
			if img, err := png.Decode(decoder); err != nil || img.Bounds().Size() != image.Pt(4, 2) {
				t.Fatalf("unexpected encoded PNG: %v, %v", img, err)
			}
		}
	}
	if count != 3 {
		t.Fatalf("got %d PNGs, want 3", count)
	}
}

func openAttachmentPNG(t *testing.T, path string) image.Image {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	img, err := png.Decode(file)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

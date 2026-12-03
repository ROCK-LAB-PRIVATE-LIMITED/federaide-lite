package tests

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rock-lab/fedlite/internal/tools"
)

func writePDF(t *testing.T, file string, streams []string, font string, fontObjects ...string) {
	t.Helper()
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	objects = append(objects, font)
	objects = append(objects, fontObjects...)
	var kids []string
	for _, content := range streams {
		id := len(objects) + 1
		kids = append(kids, fmt.Sprintf("%d 0 R", id))
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 180 72] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", id+1),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), len(kids))
	var pdf bytes.Buffer
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, object := range objects {
		offsets[i] = pdf.Len()
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	if err := os.WriteFile(file, pdf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

const symbolFont = "<< /Type /Font /Subtype /Type1 /BaseFont /Symbol >>"

func TestPDFWorkerCachesOnlyRequestedPages(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "pages.pdf")
	writePDF(t, path, []string{"", "", ""}, symbolFont)
	cache := filepath.Join(dir, "cache")
	temp := filepath.Join(cache, "render")
	if err := os.MkdirAll(temp, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{"2", "3"} {
		if code := tools.RunPDFRenderWorker([]string{path, cache, "72", "20000", page, page, "1", "0", temp}); code != 0 {
			t.Fatalf("worker on page %s exited with %d", page, code)
		}
		checkPNG(t, filepath.Join(cache, "page-000"+page+".png"))
	}
	if _, err := os.Stat(filepath.Join(cache, "page-0001.png")); !os.IsNotExist(err) {
		t.Fatalf("worker created an unrequested page: %v", err)
	}
	if total, err := os.ReadFile(filepath.Join(cache, "count.txt")); err != nil || string(total) != "3" {
		t.Fatalf("unexpected cached page count: %s, %v", total, err)
	}
	entries, err := os.ReadDir(temp)
	if err != nil || len(entries) != 0 {
		t.Fatalf("worker left temporary files: %v, %v", entries, err)
	}
}

func checkPNG(t *testing.T, path string) []int {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(f)
	_ = f.Close()
	if err != nil {
		t.Fatalf("cached page is incomplete: %v", err)
	}
	columns := make([]int, img.Bounds().Dx())
	for y := img.Bounds().Min.Y; y < img.Bounds().Max.Y; y++ {
		for x := img.Bounds().Min.X; x < img.Bounds().Max.X; x++ {
			r, _, _, _ := img.At(x, y).RGBA()
			if r < 0x8000 {
				columns[x-img.Bounds().Min.X]++
			}
		}
	}
	return columns
}

func TestPDFReadRendersGreekAndMathWithSymbolFont(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
	// Symbol's character codes for alpha, integral, summation and infinity.
	content := "BT /F1 22 Tf 8 24 Td (a) Tj 42 0 Td <F2> Tj 42 0 Td <E5> Tj 42 0 Td <A5> Tj ET"
	writePDF(t, filepath.Join(dir, "equation.pdf"), []string{content}, symbolFont)
	result := tools.ReadPath(t.Context(), dir, "equation.pdf", 0, 0, 1, 1, nil)
	_, tail, ok := strings.Cut(result, "[Attached Image: ")
	if !ok {
		t.Fatal(result)
	}
	path := strings.TrimSuffix(tail, "]")
	assertMathInk(t, checkPNG(t, path))
}

func TestPDFWorkerUsesEmbeddedType1Encoding(t *testing.T) {
	dir := t.TempDir()
	program, err := os.ReadFile(filepath.Join("..", "internal", "tools", "fonts", "StandardSymbolsPS.t1"))
	if err != nil {
		t.Fatal(err)
	}
	// In the embedded encoding '+' means integral. The font also contains
	// a real plus glyph, so falling back to Latin produces the wrong image.
	modified := strings.Replace(string(program), "dup 43 /plus put", "dup 43 /integral put", 1)
	if modified == string(program) {
		t.Fatal("test font does not contain the expected encoding")
	}
	font := "<< /Type /Font /Subtype /Type1 /BaseFont /EmbeddedMath /FontDescriptor 4 0 R >>"
	descriptor := "<< /Type /FontDescriptor /FontName /EmbeddedMath /Flags 32 /FontFile 5 0 R >>"
	fontStream := fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(modified), modified)
	path := filepath.Join(dir, "embedded.pdf")
	writePDF(t, path, []string{"BT /F1 22 Tf 8 24 Td (+) Tj ET"}, font, descriptor, fontStream)
	want := filepath.Join(dir, "symbol.pdf")
	writePDF(t, want, []string{"BT /F1 22 Tf 8 24 Td <F2> Tj ET"}, symbolFont)
	var columns [2][]int
	for i, input := range []string{path, want} {
		cache := filepath.Join(dir, fmt.Sprintf("cache%d", i))
		if code := tools.RunPDFRenderWorker([]string{input, cache, "72", "20000"}); code != 0 {
			t.Fatalf("worker exited with %d", code)
		}
		columns[i] = checkPNG(t, filepath.Join(cache, "page-0001.png"))
	}
	if !slices.Equal(columns[0], columns[1]) {
		t.Fatal("the embedded encoding did not render the same integral glyph as Symbol")
	}
}

func assertMathInk(t *testing.T, columns []int) {
	t.Helper()
	for i := range 4 {
		left, right := i*len(columns)/4, (i+1)*len(columns)/4
		ink := 0
		for _, n := range columns[left:right] {
			ink += n
		}
		if ink == 0 {
			t.Fatalf("missing math glyph %d", i+1)
		}
	}
}

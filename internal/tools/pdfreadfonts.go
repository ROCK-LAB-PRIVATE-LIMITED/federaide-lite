package tools

import (
	_ "embed"
	"strings"
	"sync"

	"github.com/go-opentype/opentype"
	"github.com/go-pdfkit/reader"
)

//go:embed fonts/StandardSymbolsPS.t1
var pdfSymbolType1 []byte

var standardSymbol = sync.OnceValues(func() (*opentype.Font, error) {
	return opentype.ParseType1(pdfSymbolType1)
})

// Prepare simple font encodings before handing the page to the rasterizer.
// TeX math fonts can use the embedded program's encoding without declaring
// an Encoding dictionary. The PDF default Latin encoding then draws the
// wrong glyphs wherever the two encodings disagree.
func preparePDFPageFonts(doc *reader.Document, pageNum int) error {
	page, err := doc.Page(pageNum)
	if err != nil {
		return err
	}
	resources, _ := doc.GetDict(page, "Resources")
	visited := make(map[reader.Ref]bool)
	preparePDFResources(doc, resources, visited, 0)
	return nil
}

func preparePDFResources(doc *reader.Document, resources reader.Dict, visited map[reader.Ref]bool, depth int) {
	if resources == nil || depth >= 32 {
		return
	}
	if fonts, ok := doc.GetDict(resources, "Font"); ok {
		for _, entry := range fonts {
			value, err := doc.Resolve(entry)
			if font, ok := reader.ToDict(value); err == nil && ok {
				preparePDFSimpleFont(doc, font)
			}
		}
	}
	for _, kind := range []reader.Name{"XObject", "Pattern"} {
		group, _ := doc.GetDict(resources, kind)
		for _, entry := range group {
			if ref, ok := entry.(reader.Ref); ok {
				if visited[ref] {
					continue
				}
				visited[ref] = true
			}
			value, err := doc.Resolve(entry)
			if stream, ok := reader.ToStream(value); err == nil && ok {
				nested, _ := doc.GetDict(stream.Dict, "Resources")
				preparePDFResources(doc, nested, visited, depth+1)
			}
		}
	}
}

func preparePDFSimpleFont(doc *reader.Document, font reader.Dict) {
	subtype, _ := reader.ToName(font.Get("Subtype"))
	if subtype != "Type1" && subtype != "MMType1" {
		return
	}

	baseFont, _ := reader.ToName(font.Get("BaseFont"))
	name := string(baseFont)
	if len(name) > 7 && name[6] == '+' {
		name = name[7:]
	}
	symbol := strings.EqualFold(name, "Symbol") || strings.EqualFold(name, "StandardSymbolsPS")
	desc, _ := doc.GetDict(font, "FontDescriptor")
	encoding, _ := doc.Resolve(font.Get("Encoding"))
	encodingName, _ := reader.ToName(encoding)
	encodingDict, custom := reader.ToDict(encoding)
	hasEmbedded := desc["FontFile"] != nil || desc["FontFile2"] != nil || desc["FontFile3"] != nil

	var program *opentype.Font
	if symbol && !hasEmbedded {
		program, _ = standardSymbol()
		if program == nil {
			return
		}
		newDesc := reader.Dict{"Type": reader.Name("FontDescriptor"), "FontName": baseFont}
		for key, value := range desc {
			newDesc[key] = value
		}
		newDesc["FontFile"] = &reader.Stream{Dict: reader.Dict{}, Raw: pdfSymbolType1}
		font["FontDescriptor"] = newDesc
	} else {
		if encodingName != "" || custom && encodingDict["BaseEncoding"] != nil {
			return
		}
		program = pdfEmbeddedType1(doc, desc)
		if program == nil {
			return
		}
	}

	if encodingName != "" && encodingName != "Symbol" && encodingName != "SymbolEncoding" {
		return
	}
	if custom && encodingDict["BaseEncoding"] != nil {
		return
	}
	var differences reader.Array
	names := make([]reader.Name, 256)
	for code := range names {
		if gid, ok := program.GlyphIndexByCode(byte(code)); ok && gid != 0 {
			if glyph, ok := program.GlyphName(gid); ok {
				names[code] = reader.Name(glyph)
			}
		}
	}
	if custom {
		raw, _ := doc.Resolve(encodingDict.Get("Differences"))
		overrides, _ := reader.ToArray(raw)
		code := 256
		for _, entry := range overrides {
			value, _ := doc.Resolve(entry)
			if n, ok := reader.ToInt(value); ok {
				code = 256
				if n >= 0 && n < 256 {
					code = int(n)
				}
			} else if glyph, ok := reader.ToName(value); ok && code < 256 {
				names[code] = glyph
				code++
			}
		}
	}
	for code, glyph := range names {
		if glyph != "" {
			differences = append(differences, reader.Integer(code), glyph)
		}
	}
	if len(differences) == 0 {
		return
	}
	font["Encoding"] = reader.Dict{"Differences": differences}

	if symbol && font["Widths"] == nil {
		face := program.NewFace(program.UnitsPerEm())
		widths := make(reader.Array, len(names))
		for code, glyph := range names {
			width := 0
			if gid, ok := program.GlyphIndexByName(string(glyph)); ok {
				width = 1000 * face.AdvanceIndex(gid) / program.UnitsPerEm()
			}
			widths[code] = reader.Integer(width)
		}
		font["FirstChar"], font["LastChar"], font["Widths"] = reader.Integer(0), reader.Integer(255), widths
	}
}

func pdfEmbeddedType1(doc *reader.Document, desc reader.Dict) *opentype.Font {
	for _, key := range []reader.Name{"FontFile", "FontFile3"} {
		value, err := doc.Resolve(desc.Get(key))
		stream, ok := reader.ToStream(value)
		if err != nil || !ok {
			continue
		}
		decoded := doc.DecodeStreamRecoveringLimit(stream, 6<<20)
		if decoded.Recovered || decoded.Image != "" || len(decoded.Data) == 0 {
			continue
		}
		if key == "FontFile" {
			font, _ := opentype.ParseType1(decoded.Data)
			return font
		}
		font, _ := opentype.ParseCFF(decoded.Data)
		return font
	}
	return nil
}

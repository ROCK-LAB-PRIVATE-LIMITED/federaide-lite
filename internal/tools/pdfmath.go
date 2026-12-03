/*
 * FEDERaiDE-Lite is a TUI agent harness that runs (almost) everywhere.
 * Copyright (C) 2026-2027  ROCK LAB PRIVATE LIMITED
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU Affero General Public License as published
 * by the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU Affero General Public License for more details.
 *
 * You should have received a copy of the GNU Affero General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package tools

import (
	"fmt"
	"math"
	"strings"
	"unicode"
)

// Adobe Symbol.afm character widths (0..255) in 1000-unit em space.
var symbolFontWidths = map[byte]uint16{
	0x20: 250, 0x21: 333, 0x22: 713, 0x23: 500, 0x24: 549, 0x25: 833, 0x26: 778, 0x27: 439,
	0x28: 333, 0x29: 333, 0x2a: 500, 0x2b: 549, 0x2c: 250, 0x2d: 549, 0x2e: 250, 0x2f: 278,
	0x30: 500, 0x31: 500, 0x32: 500, 0x33: 500, 0x34: 500, 0x35: 500, 0x36: 500, 0x37: 500,
	0x38: 500, 0x39: 500, 0x3a: 278, 0x3b: 278, 0x3c: 549, 0x3d: 549, 0x3e: 549, 0x3f: 444,
	0x40: 549, 0x41: 722, 0x42: 667, 0x43: 722, 0x44: 612, 0x45: 611, 0x46: 763, 0x47: 603,
	0x48: 722, 0x49: 333, 0x4a: 631, 0x4b: 722, 0x4c: 686, 0x4d: 889, 0x4e: 722, 0x4f: 722,
	0x50: 768, 0x51: 741, 0x52: 556, 0x53: 592, 0x54: 611, 0x55: 690, 0x56: 439, 0x57: 768,
	0x58: 645, 0x59: 795, 0x5a: 611, 0x5b: 333, 0x5c: 863, 0x5d: 333, 0x5e: 658, 0x5f: 500,
	0x60: 500, 0x61: 631, 0x62: 549, 0x63: 549, 0x64: 494, 0x65: 439, 0x66: 521, 0x67: 411,
	0x68: 603, 0x69: 329, 0x6a: 603, 0x6b: 549, 0x6c: 549, 0x6d: 576, 0x6e: 521, 0x6f: 549,
	0x70: 549, 0x71: 521, 0x72: 549, 0x73: 603, 0x74: 439, 0x75: 576, 0x76: 713, 0x77: 686,
	0x78: 493, 0x79: 686, 0x7a: 494, 0x7b: 480, 0x7c: 200, 0x7d: 480, 0x7e: 549,
	0xa2: 247, 0xa3: 549, 0xa4: 167, 0xa5: 713, 0xa6: 500, 0xab: 1042, 0xac: 987, 0xad: 603,
	0xae: 987, 0xaf: 603, 0xb0: 400, 0xb1: 549, 0xb2: 411, 0xb3: 549, 0xb4: 549, 0xb5: 713,
	0xb6: 494, 0xb7: 460, 0xb8: 549, 0xb9: 549, 0xba: 549, 0xbb: 549, 0xbc: 1000, 0xc0: 823,
	0xc1: 686, 0xc2: 795, 0xc3: 987, 0xc4: 768, 0xc5: 768, 0xc6: 823, 0xc7: 768, 0xc8: 768,
	0xc9: 713, 0xca: 713, 0xcb: 713, 0xcc: 713, 0xcd: 713, 0xce: 713, 0xcf: 713, 0xd0: 768,
	0xd1: 713, 0xd5: 823, 0xd6: 549, 0xd7: 250, 0xd8: 713, 0xd9: 603, 0xda: 603, 0xdb: 1042,
	0xdc: 987, 0xdd: 603, 0xde: 987, 0xe1: 329, 0xe5: 713, 0xf1: 329, 0xf2: 274,
}

type symSpec struct {
	b       byte
	isOp    bool
	isRel   bool
	isLarge bool
	limits  bool
}

var latexSymbols = map[string]symSpec{
	// Uppercase Greek
	"Alpha": {b: 'A'}, "Beta": {b: 'B'}, "Gamma": {b: 'G'}, "Delta": {b: 'D'},
	"Epsilon": {b: 'E'}, "Zeta": {b: 'Z'}, "Eta": {b: 'H'}, "Theta": {b: 'Q'},
	"Iota": {b: 'I'}, "Kappa": {b: 'K'}, "Lambda": {b: 'L'}, "Mu": {b: 'M'},
	"Nu": {b: 'N'}, "Xi": {b: 'X'}, "Omicron": {b: 'O'}, "Pi": {b: 'P'},
	"Rho": {b: 'R'}, "Sigma": {b: 'S'}, "Tau": {b: 'T'}, "Upsilon": {b: 'U'},
	"Phi": {b: 'F'}, "Chi": {b: 'C'}, "Psi": {b: 'Y'}, "Omega": {b: 'W'},
	// Lowercase Greek
	"alpha": {b: 'a'}, "beta": {b: 'b'}, "gamma": {b: 'g'}, "delta": {b: 'd'},
	"epsilon": {b: 'e'}, "varepsilon": {b: 'e'}, "zeta": {b: 'z'}, "eta": {b: 'h'},
	"theta": {b: 'q'}, "vartheta": {b: 'J'}, "iota": {b: 'i'}, "kappa": {b: 'k'},
	"lambda": {b: 'l'}, "mu": {b: 'm'}, "nu": {b: 'n'}, "xi": {b: 'x'},
	"omicron": {b: 'o'}, "pi": {b: 'p'}, "varpi": {b: 'v'}, "rho": {b: 'r'},
	"varrho": {b: 'r'}, "sigma": {b: 's'}, "varsigma": {b: 'V'}, "tau": {b: 't'},
	"upsilon": {b: 'u'}, "phi": {b: 'f'}, "varphi": {b: 'j'}, "chi": {b: 'c'},
	"psi": {b: 'y'}, "omega": {b: 'w'},
	// Operators, relations, arrows, logic
	"partial": {b: 0xb6}, "nabla": {b: 0xd1}, "infty": {b: 0xa5},
	"forall": {b: 0x22}, "exists": {b: 0x24}, "aleph": {b: 0xc0},
	"Im": {b: 0xc1}, "Re": {b: 0xc2}, "wp": {b: 0xc3},
	"emptyset": {b: 0xc6}, "varnothing": {b: 0xc6}, "angle": {b: 0xd0},
	"prime": {b: 0xa2}, "circ": {b: 0xb0, isOp: true}, "degree": {b: 0xb0},
	"bullet": {b: 0xb7, isOp: true}, "cdot": {b: 0xd7, isOp: true},
	"times": {b: 0xb4, isOp: true}, "div": {b: 0xb8, isOp: true},
	"pm": {b: 0xb1, isOp: true}, "otimes": {b: 0xc4, isOp: true}, "oplus": {b: 0xc5, isOp: true},
	"cap": {b: 0xc7, isOp: true}, "cup": {b: 0xc8, isOp: true},
	"wedge": {b: 0xd9, isOp: true}, "land": {b: 0xd9, isOp: true},
	"vee": {b: 0xda, isOp: true}, "lor": {b: 0xda, isOp: true},
	"neg": {b: 0xd8}, "lnot": {b: 0xd8},
	"leq": {b: 0xa3, isRel: true}, "le": {b: 0xa3, isRel: true},
	"geq": {b: 0xb3, isRel: true}, "ge": {b: 0xb3, isRel: true},
	"neq": {b: 0xb9, isRel: true}, "ne": {b: 0xb9, isRel: true},
	"equiv": {b: 0xba, isRel: true}, "approx": {b: 0xbb, isRel: true},
	"propto": {b: 0xb5, isRel: true}, "sim": {b: 0x7e, isRel: true},
	"cong": {b: 0x40, isRel: true}, "perp": {b: 0x5e, isRel: true},
	"in": {b: 0xce, isRel: true}, "notin": {b: 0xcf, isRel: true},
	"subset": {b: 0xcc, isRel: true}, "subseteq": {b: 0xcd, isRel: true},
	"supset": {b: 0xc9, isRel: true}, "supseteq": {b: 0xca, isRel: true},
	"to": {b: 0xae, isRel: true}, "rightarrow": {b: 0xae, isRel: true},
	"leftarrow": {b: 0xac, isRel: true}, "leftrightarrow": {b: 0xab, isRel: true},
	"uparrow": {b: 0xad}, "downarrow": {b: 0xaf},
	"Rightarrow": {b: 0xde, isRel: true}, "implies": {b: 0xde, isRel: true},
	"Leftarrow": {b: 0xdc, isRel: true}, "Leftrightarrow": {b: 0xdb, isRel: true},
	"iff":  {b: 0xdb, isRel: true},
	"dots": {b: 0xbc}, "ldots": {b: 0xbc}, "cdots": {b: 0xbc},
	"langle": {b: 0xe1}, "rangle": {b: 0xf1},
	"sum":  {b: 0xe5, isLarge: true, limits: true},
	"prod": {b: 0xd5, isLarge: true, limits: true},
	"int":  {b: 0xf2, isLarge: true, limits: false},
}

var latexUprightFuncs = map[string]bool{
	"sin": true, "cos": true, "tan": true, "cot": true, "sec": true, "csc": true,
	"arcsin": true, "arccos": true, "arctan": true, "sinh": true, "cosh": true, "tanh": true,
	"log": true, "ln": true, "lg": true, "exp": true, "det": true, "dim": true,
	"ker": true, "deg": true, "gcd": true, "arg": true, "Pr": true,
	"lim": true, "max": true, "min": true, "sup": true, "inf": true,
}

type mathBox struct {
	w       float64
	ascent  float64
	descent float64
	isBreak bool // top-level relation/operator suitable for wrapping display math
	draw    func(w *streamingPDFWriter, x, baseY float64, col pdfColor)
}

type mathCtx struct {
	writer  *streamingPDFWriter
	fontSz  float64
	display bool
	style   string // "", "bf", "rm", "it", "cal", "bb"
	depth   int
}

func (mc mathCtx) withSize(sz float64) mathCtx {
	if sz < 5.5 {
		sz = 5.5
	}
	mc.fontSz = sz
	return mc
}

func (mc mathCtx) withStyle(st string) mathCtx {
	mc.style = st
	return mc
}

type latexParser struct {
	src string
	pos int
}

func (p *latexParser) skipSpaces() {
	for p.pos < len(p.src) && unicode.IsSpace(rune(p.src[p.pos])) {
		p.pos++
	}
}

func (p *latexParser) readCommand() string {
	p.pos++ // skip '\'
	if p.pos >= len(p.src) {
		return ""
	}
	c := p.src[p.pos]
	if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
		p.pos++
		return string(c)
	}
	start := p.pos
	for p.pos < len(p.src) {
		ch := p.src[p.pos]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
			p.pos++
		} else {
			break
		}
	}
	return p.src[start:p.pos]
}

func (p *latexParser) readBracedRaw() string {
	p.skipSpaces()
	if p.pos >= len(p.src) {
		return ""
	}
	if p.src[p.pos] != '{' {
		if p.src[p.pos] == '\\' {
			return "\\" + p.readCommand()
		}
		ch := p.src[p.pos : p.pos+1]
		p.pos++
		return ch
	}
	p.pos++ // skip '{'
	start := p.pos
	depth := 1
	for p.pos < len(p.src) && depth > 0 {
		if p.src[p.pos] == '\\' && p.pos+1 < len(p.src) {
			p.pos += 2
			continue
		}
		if p.src[p.pos] == '{' {
			depth++
		} else if p.src[p.pos] == '}' {
			depth--
			if depth == 0 {
				res := p.src[start:p.pos]
				p.pos++
				return res
			}
		}
		p.pos++
	}
	return p.src[start:p.pos]
}

func (p *latexParser) readOptBracketRaw() (string, bool) {
	p.skipSpaces()
	if p.pos >= len(p.src) || p.src[p.pos] != '[' {
		return "", false
	}
	p.pos++
	start := p.pos
	depth := 1
	for p.pos < len(p.src) && depth > 0 {
		if p.src[p.pos] == '[' {
			depth++
		} else if p.src[p.pos] == ']' {
			depth--
			if depth == 0 {
				res := p.src[start:p.pos]
				p.pos++
				return res, true
			}
		}
		p.pos++
	}
	return p.src[start:p.pos], true
}

func pdfEscapeSymbolByte(b byte) string {
	switch b {
	case '\\', '(', ')':
		return "\\" + string(b)
	default:
		if b >= 0x20 && b <= 0x7e {
			return string(b)
		}
		return fmt.Sprintf("\\%03o", b)
	}
}

func symbolByteWidth(b byte, sz float64) float64 {
	if w, ok := symbolFontWidths[b]; ok {
		return (float64(w) / 1000.0) * sz
	}
	return 0.55 * sz
}

func makeSymbolBox(b byte, sz float64) mathBox {
	w := symbolByteWidth(b, sz)
	return mathBox{
		w:       w,
		ascent:  sz * 0.75,
		descent: sz * 0.22,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			wr.pageStream.WriteString(fmt.Sprintf("BT /F13 %.2f Tf %.3f %.3f %.3f rg %.2f %.2f Td (%s) Tj ET\n",
				sz, col.r, col.g, col.b, x, baseY, pdfEscapeSymbolByte(b)))
		},
	}
}

func makeTextBox(text, fontRef string, family string, bold, italic bool, sz float64) mathBox {
	w := measureTextWidth(text, family, bold, italic, nil, sz)
	return mathBox{
		w:       w,
		ascent:  sz * 0.74,
		descent: sz * 0.22,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			wr.pageStream.WriteString(fmt.Sprintf("BT /%s %.2f Tf %.3f %.3f %.3f rg %.2f %.2f Td %s Tj ET\n",
				fontRef, sz, col.r, col.g, col.b, x, baseY, pdfEscapeWinAnsi(toWinAnsiBytes(text))))
		},
	}
}

func makeSpacerBox(w float64) mathBox {
	return mathBox{w: w, draw: func(*streamingPDFWriter, float64, float64, pdfColor) {}}
}

func makeHListBox(items []mathBox) mathBox {
	var totalW, maxAsc, maxDesc float64
	for _, it := range items {
		totalW += it.w
		if it.ascent > maxAsc {
			maxAsc = it.ascent
		}
		if it.descent > maxDesc {
			maxDesc = it.descent
		}
	}
	return mathBox{
		w:       totalW,
		ascent:  maxAsc,
		descent: maxDesc,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			cx := x
			for _, it := range items {
				if it.draw != nil {
					it.draw(wr, cx, baseY, col)
				}
				cx += it.w
			}
		},
	}
}

func makeHBarBox(sz float64, style string) mathBox {
	bold := style == "bf"
	italic := style != "rm" && style != "bf"
	fRef := selectFontRef("serif", bold, italic)
	base := makeTextBox("h", fRef, "serif", bold, italic, sz)
	return mathBox{
		w:       base.w,
		ascent:  base.ascent,
		descent: base.descent,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			if base.draw != nil {
				base.draw(wr, x, baseY, col)
			}
			// Crisp Planck-constant slash across upper ascender of 'h'
			y1 := baseY + sz*0.50
			y2 := baseY + sz*0.60
			wr.drawLine(x+base.w*0.05, y1, x+base.w*0.62, y2, col, math.Max(0.45, sz*0.055))
		},
	}
}

func makeDoubleStruckBox(text string, sz float64) mathBox {
	fRef := selectFontRef("serif", true, false)
	base := makeTextBox(text, fRef, "serif", true, false, sz)
	return mathBox{
		w:       base.w + sz*0.08,
		ascent:  base.ascent,
		descent: base.descent,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			if base.draw != nil {
				base.draw(wr, x+sz*0.06, baseY, col)
			}
			// Double vertical stem bar for \mathbb letters like R, N, Z, C
			lw := math.Max(0.45, sz*0.05)
			wr.drawLine(x+sz*0.14, baseY+0.2, x+sz*0.14, baseY+sz*0.66, col, lw)
		},
	}
}

func makeFractionBox(num, den mathBox, sz float64) mathBox {
	pad := sz * 0.14
	bw := math.Max(num.w, den.w) + pad*2
	axis := sz * 0.28
	gap := math.Max(1.6, sz*0.16)
	asc := axis + gap + num.descent + num.ascent
	desc := math.Max(0, den.ascent+den.descent+gap-axis)
	lw := math.Max(0.45, sz*0.055)
	return mathBox{
		w:       bw,
		ascent:  asc,
		descent: desc,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			nx := x + (bw-num.w)/2.0
			ny := baseY + axis + gap + num.descent
			if num.draw != nil {
				num.draw(wr, nx, ny, col)
			}
			wr.drawLine(x+pad*0.3, baseY+axis, x+bw-pad*0.3, baseY+axis, col, lw)
			dx := x + (bw-den.w)/2.0
			dy := baseY + axis - gap - den.ascent
			if den.draw != nil {
				den.draw(wr, dx, dy, col)
			}
		},
	}
}

func makeSqrtBox(index *mathBox, body mathBox, sz float64) mathBox {
	hookW := sz * 0.55
	idxExtra := 0.0
	if index != nil && index.w > hookW*0.45 {
		idxExtra = index.w - hookW*0.45
	}
	padTop := math.Max(1.8, sz*0.18)
	padRight := sz * 0.14
	totW := idxExtra + hookW + body.w + padRight
	asc := body.ascent + padTop + 0.8
	if index != nil {
		idxTop := sz*0.42 + index.ascent + index.descent
		if idxTop > asc {
			asc = idxTop
		}
	}
	desc := math.Max(body.descent, sz*0.18)
	lw := math.Max(0.5, sz*0.055)

	return mathBox{
		w:       totW,
		ascent:  asc,
		descent: desc,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			rx := x + idxExtra
			topY := baseY + body.ascent + padTop
			botY := baseY - math.Max(body.descent*0.75, sz*0.12)
			midY := baseY + sz*0.26
			wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w 1 J 1 j %.2f %.2f m %.2f %.2f l %.2f %.2f l %.2f %.2f l %.2f %.2f l S Q\n",
				col.r, col.g, col.b, lw,
				rx, midY,
				rx+hookW*0.24, midY+sz*0.06,
				rx+hookW*0.52, botY,
				rx+hookW*0.95, topY,
				rx+hookW+body.w+padRight*0.6, topY))
			if index != nil && index.draw != nil {
				index.draw(wr, x, baseY+sz*0.42+index.descent, col)
			}
			if body.draw != nil {
				body.draw(wr, rx+hookW, baseY, col)
			}
		},
	}
}

func makeDelimiterBox(delim string, topYRel, botYRel, sz float64, isLeft bool) mathBox {
	totH := topYRel + botYRel
	if totH <= sz*1.32 && delim != "\\langle" && delim != "\\rangle" {
		switch delim {
		case "(", ")", "[", "]", "|", "{", "}":
			fRef := selectFontRef("serif", false, false)
			return makeTextBox(delim, fRef, "serif", false, false, sz)
		}
	}

	lw := math.Max(0.6, sz*0.065)
	switch delim {
	case "(", ")":
		dw := math.Max(sz*0.36, math.Min(sz*0.72, totH*0.16))
		return mathBox{
			w: dw, ascent: topYRel, descent: botYRel,
			draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
				yTop := baseY + topYRel
				yBot := baseY - botYRel
				if delim == "(" {
					xEdge := x + dw*0.82
					xCtrl := x + dw*0.05
					wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f %.2f %.2f %.2f %.2f c S Q\n",
						col.r, col.g, col.b, lw, xEdge, yTop, xCtrl, yTop-totH*0.22, xCtrl, yBot+totH*0.22, xEdge, yBot))
				} else {
					xEdge := x + dw*0.18
					xCtrl := x + dw*0.95
					wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f %.2f %.2f %.2f %.2f c S Q\n",
						col.r, col.g, col.b, lw, xEdge, yTop, xCtrl, yTop-totH*0.22, xCtrl, yBot+totH*0.22, xEdge, yBot))
				}
			},
		}
	case "[", "]":
		dw := sz * 0.36
		return mathBox{
			w: dw, ascent: topYRel, descent: botYRel,
			draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
				yTop := baseY + topYRel
				yBot := baseY - botYRel
				if delim == "[" {
					x0, x1 := x+dw*0.85, x+dw*0.28
					wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f l %.2f %.2f l %.2f %.2f l S Q\n",
						col.r, col.g, col.b, lw, x0, yTop, x1, yTop, x1, yBot, x0, yBot))
				} else {
					x0, x1 := x+dw*0.15, x+dw*0.72
					wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f l %.2f %.2f l %.2f %.2f l S Q\n",
						col.r, col.g, col.b, lw, x0, yTop, x1, yTop, x1, yBot, x0, yBot))
				}
			},
		}
	case "{", "}":
		dw := math.Max(sz*0.44, math.Min(sz*0.75, totH*0.16))
		return mathBox{
			w: dw, ascent: topYRel, descent: botYRel,
			draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
				yTop := baseY + topYRel
				yBot := baseY - botYRel
				yMid := (yTop + yBot) / 2.0
				if delim == "{" {
					xOut, xStem, xTip := x+dw*0.85, x+dw*0.45, x+dw*0.12
					wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c S Q\n",
						col.r, col.g, col.b, lw,
						xOut, yTop, xStem, yTop, xStem, yMid+totH*0.12, xTip, yMid,
						xStem, yMid-totH*0.12, xStem, yBot, xOut, yBot))
				} else {
					xOut, xStem, xTip := x+dw*0.15, x+dw*0.55, x+dw*0.88
					wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c S Q\n",
						col.r, col.g, col.b, lw,
						xOut, yTop, xStem, yTop, xStem, yMid+totH*0.12, xTip, yMid,
						xStem, yMid-totH*0.12, xStem, yBot, xOut, yBot))
				}
			},
		}
	case "|":
		dw := sz * 0.28
		return mathBox{
			w: dw, ascent: topYRel, descent: botYRel,
			draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
				wr.drawLine(x+dw*0.5, baseY-botYRel, x+dw*0.5, baseY+topYRel, col, lw)
			},
		}
	case "\\|", "‖":
		dw := sz * 0.42
		return mathBox{
			w: dw, ascent: topYRel, descent: botYRel,
			draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
				wr.drawLine(x+dw*0.33, baseY-botYRel, x+dw*0.33, baseY+topYRel, col, lw)
				wr.drawLine(x+dw*0.67, baseY-botYRel, x+dw*0.67, baseY+topYRel, col, lw)
			},
		}
	case "\\langle", "\\rangle":
		dw := math.Max(sz*0.38, math.Min(sz*0.65, totH*0.18))
		return mathBox{
			w: dw, ascent: topYRel, descent: botYRel,
			draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
				yTop := baseY + topYRel
				yBot := baseY - botYRel
				yMid := (yTop + yBot) / 2.0
				if delim == "\\langle" {
					wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f l %.2f %.2f l S Q\n",
						col.r, col.g, col.b, lw, x+dw*0.85, yTop, x+dw*0.20, yMid, x+dw*0.85, yBot))
				} else {
					wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f l %.2f %.2f l S Q\n",
						col.r, col.g, col.b, lw, x+dw*0.15, yTop, x+dw*0.80, yMid, x+dw*0.15, yBot))
				}
			},
		}
	default:
		_ = isLeft
		return makeSpacerBox(0)
	}
}

func wrapStretchyDelimiters(leftDelim string, inner mathBox, rightDelim string, sz float64) mathBox {
	top := math.Max(inner.ascent+1.5, sz*0.78)
	bot := math.Max(inner.descent+1.5, sz*0.24)
	lb := makeDelimiterBox(leftDelim, top, bot, sz, true)
	rb := makeDelimiterBox(rightDelim, top, bot, sz, false)
	return makeHListBox([]mathBox{lb, inner, rb})
}

func makeAccentBox(kind string, base mathBox, sz float64) mathBox {
	accH := sz * 0.24
	if kind == "vec" {
		accH = sz * 0.28
	}
	lw := math.Max(0.45, sz*0.05)
	return mathBox{
		w:       base.w,
		ascent:  base.ascent + accH + 1.0,
		descent: base.descent,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			if base.draw != nil {
				base.draw(wr, x, baseY, col)
			}
			y := baseY + base.ascent + 1.5
			cx := x + base.w/2.0
			switch kind {
			case "hat", "widehat":
				hw := math.Min(base.w*0.42, sz*0.32)
				wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f l %.2f %.2f l S Q\n",
					col.r, col.g, col.b, lw, cx-hw, y, cx, y+accH*0.8, cx+hw, y))
			case "bar", "overline":
				pad := math.Min(base.w*0.08, 1.5)
				wr.drawLine(x+pad, y+0.6, x+base.w-pad, y+0.6, col, lw)
			case "vec":
				x0 := x + base.w*0.1
				x1 := x + base.w*0.9
				yv := y + accH*0.45
				wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f l %.2f %.2f m %.2f %.2f l %.2f %.2f l S Q\n",
					col.r, col.g, col.b, lw, x0, yv, x1, yv, x1-sz*0.14, yv+sz*0.09, x1, yv, x1-sz*0.14, yv-sz*0.09))
			case "tilde", "widetilde":
				hw := math.Min(base.w*0.42, sz*0.32)
				wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f %.2f %.2f %.2f %.2f c S Q\n",
					col.r, col.g, col.b, lw, cx-hw, y, cx-hw*0.3, y+accH*1.1, cx+hw*0.3, y-accH*0.4, cx+hw, y+accH*0.5))
			case "dot":
				wr.drawRect(cx-lw*0.7, y, lw*1.4, lw*1.4, col, pdfColor{}, 0)
			case "ddot":
				d := sz * 0.12
				wr.drawRect(cx-d-lw*0.6, y, lw*1.3, lw*1.3, col, pdfColor{}, 0)
				wr.drawRect(cx+d-lw*0.6, y, lw*1.3, lw*1.3, col, pdfColor{}, 0)
			}
		},
	}
}

func makeMatrixBox(env string, bodyRaw string, mc mathCtx) mathBox {
	rowStrs := strings.Split(bodyRaw, `\\`)
	var grid [][]mathBox
	maxCols := 0
	for _, rStr := range rowStrs {
		if strings.TrimSpace(rStr) == "" && len(rowStrs) > 1 {
			continue
		}
		colStrs := strings.Split(rStr, "&")
		row := make([]mathBox, len(colStrs))
		for c, cStr := range colStrs {
			row[c] = parseMathExpr(strings.TrimSpace(cStr), mc)
		}
		if len(row) > maxCols {
			maxCols = len(row)
		}
		grid = append(grid, row)
	}
	if len(grid) == 0 || maxCols == 0 {
		return makeSpacerBox(0)
	}

	colW := make([]float64, maxCols)
	rowAsc := make([]float64, len(grid))
	rowDesc := make([]float64, len(grid))
	for r, row := range grid {
		rowAsc[r] = mc.fontSz * 0.65
		rowDesc[r] = mc.fontSz * 0.25
		for c, cell := range row {
			if cell.w > colW[c] {
				colW[c] = cell.w
			}
			if cell.ascent > rowAsc[r] {
				rowAsc[r] = cell.ascent
			}
			if cell.descent > rowDesc[r] {
				rowDesc[r] = cell.descent
			}
		}
	}

	colGap := mc.fontSz * 0.65
	rowGap := mc.fontSz * 0.35
	innerW := 0.0
	for c, cw := range colW {
		innerW += cw
		if c < maxCols-1 {
			innerW += colGap
		}
	}
	totH := 0.0
	for r := range grid {
		totH += rowAsc[r] + rowDesc[r]
		if r < len(grid)-1 {
			totH += rowGap
		}
	}

	axis := mc.fontSz * 0.28
	topRel := totH/2.0 + axis
	botRel := totH/2.0 - axis

	innerBox := mathBox{
		w:       innerW,
		ascent:  topRel,
		descent: botRel,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			curTop := baseY + topRel
			for r, row := range grid {
				rowBase := curTop - rowAsc[r]
				cx := x
				for c := 0; c < len(row); c++ {
					cell := row[c]
					dx := cx + (colW[c]-cell.w)/2.0
					if env == "cases" || env == "aligned" {
						dx = cx
					}
					if cell.draw != nil {
						cell.draw(wr, dx, rowBase, col)
					}
					cx += colW[c] + colGap
				}
				curTop -= rowAsc[r] + rowDesc[r] + rowGap
			}
		},
	}

	var lDel, rDel string
	switch env {
	case "pmatrix":
		lDel, rDel = "(", ")"
	case "bmatrix":
		lDel, rDel = "[", "]"
	case "vmatrix":
		lDel, rDel = "|", "|"
	case "Bmatrix":
		lDel, rDel = "{", "}"
	case "Vmatrix":
		lDel, rDel = "\\|", "\\|"
	case "cases":
		lDel, rDel = "{", ""
	}
	if lDel == "" && rDel == "" {
		return innerBox
	}
	return wrapStretchyDelimiters(lDel, innerBox, rDel, mc.fontSz)
}

func makeIntegralBox(count int, hasCircle bool, sz float64) mathBox {
	scale := 1.45
	intSz := sz * scale
	singleW := symbolByteWidth(0xf2, intSz)
	step := singleW * 0.72
	totW := singleW + float64(count-1)*step
	asc := intSz * 0.74
	desc := intSz * 0.24
	return mathBox{
		w:       totW,
		ascent:  asc,
		descent: desc,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			yShift := baseY - sz*0.12
			for i := 0; i < count; i++ {
				ix := x + float64(i)*step
				wr.pageStream.WriteString(fmt.Sprintf("BT /F13 %.2f Tf %.3f %.3f %.3f rg %.2f %.2f Td (%s) Tj ET\n",
					intSz, col.r, col.g, col.b, ix, yShift, pdfEscapeSymbolByte(0xf2)))
			}
			if hasCircle {
				cx := x + totW*0.50
				cy := baseY + sz*0.28
				rad := sz * 0.22
				k := rad * 0.5523
				lw := math.Max(0.45, sz*0.05)
				wr.pageStream.WriteString(fmt.Sprintf("q %.3f %.3f %.3f RG %.2f w %.2f %.2f m %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c %.2f %.2f %.2f %.2f %.2f %.2f c S Q\n",
					col.r, col.g, col.b, lw,
					cx+rad, cy,
					cx+rad, cy+k, cx+k, cy+rad, cx, cy+rad,
					cx-k, cy+rad, cx-rad, cy+k, cx-rad, cy,
					cx-rad, cy-k, cx-k, cy-rad, cx, cy-rad,
					cx+k, cy-rad, cx+rad, cy-k, cx+rad, cy))
			}
		},
	}
}

func attachScripts(base mathBox, sup, sub *mathBox, centerLimits bool, sz float64) mathBox {
	if sup == nil && sub == nil {
		return base
	}
	if centerLimits {
		maxW := base.w
		if sup != nil && sup.w > maxW {
			maxW = sup.w
		}
		if sub != nil && sub.w > maxW {
			maxW = sub.w
		}
		gap := sz * 0.12
		asc := base.ascent
		desc := base.descent
		if sup != nil {
			asc += gap + sup.ascent + sup.descent
		}
		if sub != nil {
			desc += gap + sub.ascent + sub.descent
		}
		return mathBox{
			w:       maxW,
			ascent:  asc,
			descent: desc,
			draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
				if base.draw != nil {
					base.draw(wr, x+(maxW-base.w)/2.0, baseY, col)
				}
				if sup != nil && sup.draw != nil {
					sy := baseY + base.ascent + gap + sup.descent
					sup.draw(wr, x+(maxW-sup.w)/2.0, sy, col)
				}
				if sub != nil && sub.draw != nil {
					sy := baseY - base.descent - gap - sub.ascent
					sub.draw(wr, x+(maxW-sub.w)/2.0, sy, col)
				}
			},
		}
	}

	scriptW := 0.0
	if sup != nil && sup.w > scriptW {
		scriptW = sup.w
	}
	if sub != nil && sub.w > scriptW {
		scriptW = sub.w
	}
	supBaseOffset := math.Max(base.ascent*0.56, sz*0.38)
	subBaseOffset := math.Max(base.descent*0.65, sz*0.24)
	asc := base.ascent
	desc := base.descent
	if sup != nil {
		if t := supBaseOffset + sup.ascent; t > asc {
			asc = t
		}
	}
	if sub != nil {
		if d := subBaseOffset + sub.descent; d > desc {
			desc = d
		}
	}
	return mathBox{
		w:       base.w + scriptW + sz*0.06,
		ascent:  asc,
		descent: desc,
		draw: func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
			if base.draw != nil {
				base.draw(wr, x, baseY, col)
			}
			sx := x + base.w + sz*0.03
			if sup != nil && sup.draw != nil {
				sup.draw(wr, sx, baseY+supBaseOffset, col)
			}
			if sub != nil && sub.draw != nil {
				sub.draw(wr, sx, baseY-subBaseOffset, col)
			}
		},
	}
}

func parseMathExpr(src string, mc mathCtx) mathBox {
	items := parseMathItems(src, mc)
	return makeHListBox(items)
}

func parseMathItems(src string, mc mathCtx) []mathBox {
	if mc.depth > 24 {
		return []mathBox{makeTextBox(src, selectFontRef("serif", false, false), "serif", false, false, mc.fontSz)}
	}
	mc.depth++
	p := &latexParser{src: src}
	var items []mathBox

	parseAtom := func() (box mathBox, canCenterLimits bool, isBreak bool, ok bool) {
		p.skipSpaces()
		if p.pos >= len(p.src) {
			return mathBox{}, false, false, false
		}
		ch := p.src[p.pos]
		if ch == '{' {
			inner := p.readBracedRaw()
			return parseMathExpr(inner, mc), false, false, true
		}
		if ch == '\\' {
			cmd := p.readCommand()
			switch cmd {
			case ",", "thinspace":
				return makeSpacerBox(mc.fontSz * 0.16), false, false, true
			case ":", ";":
				return makeSpacerBox(mc.fontSz * 0.25), false, false, true
			case "quad":
				return makeSpacerBox(mc.fontSz * 0.90), false, false, true
			case "qquad":
				return makeSpacerBox(mc.fontSz * 1.80), false, false, true
			case "!":
				return makeSpacerBox(-mc.fontSz * 0.12), false, false, true
			case " ":
				return makeSpacerBox(mc.fontSz * 0.28), false, false, true
			case "{", "}":
				return makeTextBox(cmd, selectFontRef("serif", false, false), "serif", false, false, mc.fontSz), false, false, true
			case "|":
				return makeDelimiterBox("\\|", mc.fontSz*0.75, mc.fontSz*0.24, mc.fontSz, true), false, false, true
			case "hbar":
				return makeHBarBox(mc.fontSz, mc.style), false, false, true
			case "frac", "dfrac", "tfrac":
				numRaw := p.readBracedRaw()
				denRaw := p.readBracedRaw()
				subSz := mc.fontSz * 0.80
				if !mc.display && cmd != "dfrac" {
					subSz = mc.fontSz * 0.72
				}
				subMc := mc.withSize(subSz)
				return makeFractionBox(parseMathExpr(numRaw, subMc), parseMathExpr(denRaw, subMc), mc.fontSz), false, false, true
			case "sqrt":
				var idxBox *mathBox
				if idxRaw, hasOpt := p.readOptBracketRaw(); hasOpt {
					b := parseMathExpr(idxRaw, mc.withSize(mc.fontSz*0.56))
					idxBox = &b
				}
				bodyRaw := p.readBracedRaw()
				return makeSqrtBox(idxBox, parseMathExpr(bodyRaw, mc), mc.fontSz), false, false, true
			case "mathbf", "boldsymbol", "bm":
				arg := p.readBracedRaw()
				return parseMathExpr(arg, mc.withStyle("bf")), false, false, true
			case "mathrm", "operatorname":
				arg := p.readBracedRaw()
				return parseMathExpr(arg, mc.withStyle("rm")), false, false, true
			case "mathit":
				arg := p.readBracedRaw()
				return parseMathExpr(arg, mc.withStyle("it")), false, false, true
			case "mathcal":
				arg := p.readBracedRaw()
				return parseMathExpr(arg, mc.withStyle("cal")), false, false, true
			case "mathbb":
				arg := p.readBracedRaw()
				return parseMathExpr(arg, mc.withStyle("bb")), false, false, true
			case "text", "mbox", "textrm":
				arg := p.readBracedRaw()
				fRef := selectFontRef("sans", false, false)
				return makeTextBox(arg, fRef, "sans", false, false, mc.fontSz), false, false, true
			case "textbf":
				arg := p.readBracedRaw()
				fRef := selectFontRef("sans", true, false)
				return makeTextBox(arg, fRef, "sans", true, false, mc.fontSz), false, false, true
			case "textit":
				arg := p.readBracedRaw()
				fRef := selectFontRef("sans", false, true)
				return makeTextBox(arg, fRef, "sans", false, true, mc.fontSz), false, false, true
			case "hat", "widehat", "bar", "overline", "vec", "tilde", "widetilde", "dot", "ddot":
				arg := p.readBracedRaw()
				return makeAccentBox(cmd, parseMathExpr(arg, mc), mc.fontSz), false, false, true
			case "left":
				p.skipSpaces()
				lDel := "."
				if p.pos < len(p.src) {
					if p.src[p.pos] == '\\' {
						lDel = "\\" + p.readCommand()
					} else {
						lDel = p.src[p.pos : p.pos+1]
						p.pos++
					}
				}
				if lDel == "." {
					lDel = ""
				}
				// Find matching \right at depth 0
				start := p.pos
				depth := 1
				rDel := ""
				for p.pos < len(p.src) {
					if p.src[p.pos] == '\\' {
						saved := p.pos
						subCmd := p.readCommand()
						if subCmd == "left" {
							depth++
						} else if subCmd == "right" {
							depth--
							if depth == 0 {
								innerRaw := p.src[start:saved]
								p.skipSpaces()
								if p.pos < len(p.src) {
									if p.src[p.pos] == '\\' {
										rDel = "\\" + p.readCommand()
									} else {
										rDel = p.src[p.pos : p.pos+1]
										p.pos++
									}
								}
								if rDel == "." {
									rDel = ""
								}
								inner := parseMathExpr(innerRaw, mc)
								return wrapStretchyDelimiters(lDel, inner, rDel, mc.fontSz), false, false, true
							}
						}
						continue
					}
					p.pos++
				}
				return parseMathExpr(p.src[start:], mc), false, false, true
			case "begin":
				env := strings.TrimSpace(p.readBracedRaw())
				endTag := `\end{` + env + `}`
				rest := p.src[p.pos:]
				if idx := strings.Index(rest, endTag); idx != -1 {
					bodyRaw := rest[:idx]
					p.pos += idx + len(endTag)
					return makeMatrixBox(env, bodyRaw, mc), false, false, true
				}
				return makeTextBox(env, selectFontRef("serif", false, false), "serif", false, false, mc.fontSz), false, false, true
			case "iint":
				return makeIntegralBox(2, false, mc.fontSz), false, false, true
			case "iiint":
				return makeIntegralBox(3, false, mc.fontSz), false, false, true
			case "oint":
				return makeIntegralBox(1, true, mc.fontSz), false, false, true
			case "int":
				if mc.display {
					return makeIntegralBox(1, false, mc.fontSz), false, false, true
				}
				return makeSymbolBox(0xf2, mc.fontSz*1.22), false, false, true
			}

			if sp, okSym := latexSymbols[cmd]; okSym {
				sz := mc.fontSz
				if sp.isLarge && mc.display {
					sz = mc.fontSz * 1.48
				} else if sp.isLarge {
					sz = mc.fontSz * 1.15
				}
				sb := makeSymbolBox(sp.b, sz)
				if sp.isLarge && mc.display {
					sb.ascent = sz * 0.58
					sb.descent = sz * 0.36
					origDraw := sb.draw
					sb.draw = func(wr *streamingPDFWriter, x, baseY float64, col pdfColor) {
						origDraw(wr, x, baseY-sz*0.14, col)
					}
				}
				if sp.isOp || sp.isRel {
					pad := mc.fontSz * 0.14
					if sp.isRel {
						pad = mc.fontSz * 0.22
					}
					return makeHListBox([]mathBox{makeSpacerBox(pad), sb, makeSpacerBox(pad)}), false, sp.isRel, true
				}
				return sb, sp.limits && mc.display, false, true
			}

			if latexUprightFuncs[cmd] {
				fRef := selectFontRef("serif", false, false)
				b := makeTextBox(cmd, fRef, "serif", false, false, mc.fontSz)
				pad := mc.fontSz * 0.14
				lim := mc.display && (cmd == "lim" || cmd == "max" || cmd == "min" || cmd == "sup" || cmd == "inf")
				return makeHListBox([]mathBox{b, makeSpacerBox(pad)}), lim, false, true
			}

			fRef := selectFontRef("serif", false, false)
			return makeTextBox(cmd, fRef, "serif", false, false, mc.fontSz), false, false, true
		}

		// Plain characters
		p.pos++
		s := string(ch)
		switch ch {
		case '+', '-':
			if len(items) == 0 {
				return makeTextBox(s, selectFontRef("serif", false, false), "serif", false, false, mc.fontSz), false, false, true
			}
			pad := mc.fontSz * 0.18
			b := makeTextBox(s, selectFontRef("serif", false, false), "serif", false, false, mc.fontSz)
			return makeHListBox([]mathBox{makeSpacerBox(pad), b, makeSpacerBox(pad)}), false, true, true
		case '=', '<', '>':
			pad := mc.fontSz * 0.22
			b := makeTextBox(s, selectFontRef("serif", false, false), "serif", false, false, mc.fontSz)
			return makeHListBox([]mathBox{makeSpacerBox(pad), b, makeSpacerBox(pad)}), false, true, true
		case ',', ';':
			b := makeTextBox(s, selectFontRef("serif", false, false), "serif", false, false, mc.fontSz)
			return makeHListBox([]mathBox{b, makeSpacerBox(mc.fontSz * 0.14)}), false, false, true
		case '(', ')', '[', ']', '|', '/', '.', ':', '!':
			return makeTextBox(s, selectFontRef("serif", false, false), "serif", false, false, mc.fontSz), false, false, true
		default:
			if ch >= '0' && ch <= '9' {
				bold := mc.style == "bf"
				return makeTextBox(s, selectFontRef("serif", bold, false), "serif", bold, false, mc.fontSz), false, false, true
			}
			if mc.style == "bb" {
				return makeDoubleStruckBox(s, mc.fontSz), false, false, true
			}
			bold := mc.style == "bf" || mc.style == "cal"
			italic := mc.style != "rm" && mc.style != "bf"
			if mc.style == "cal" {
				italic = true
			}
			return makeTextBox(s, selectFontRef("serif", bold, italic), "serif", bold, italic, mc.fontSz), false, false, true
		}
	}

	for {
		base, centerLim, isBreak, ok := parseAtom()
		if !ok {
			break
		}
		var supBox, subBox *mathBox
		for {
			p.skipSpaces()
			if p.pos >= len(p.src) {
				break
			}
			if p.src[p.pos] == '^' && supBox == nil {
				p.pos++
				arg := p.readBracedRaw()
				b := parseMathExpr(arg, mc.withSize(mc.fontSz*0.70))
				supBox = &b
			} else if p.src[p.pos] == '_' && subBox == nil {
				p.pos++
				arg := p.readBracedRaw()
				b := parseMathExpr(arg, mc.withSize(mc.fontSz*0.70))
				subBox = &b
			} else {
				break
			}
		}
		outBox := attachScripts(base, supBox, subBox, centerLim, mc.fontSz)
		outBox.isBreak = isBreak
		items = append(items, outBox)
	}
	return items
}

func layoutInlineMath(expr string, fontSz float64) *mathBox {
	b := parseMathExpr(strings.TrimSpace(expr), mathCtx{fontSz: fontSz, display: false})
	return &b
}

func (w *streamingPDFWriter) renderDisplayMath(expr string, cw float64) {
	st := w.style.body
	sz := math.Max(11.0, st.fontSize*1.08)
	items := parseMathItems(strings.TrimSpace(expr), mathCtx{writer: w, fontSz: sz, display: true})
	if len(items) == 0 {
		return
	}

	// Wrap long display equations at top-level operators/relations if wider than content width
	var lines [][]mathBox
	var cur []mathBox
	curW := 0.0
	for _, it := range items {
		if curW+it.w > cw && len(cur) > 0 {
			splitAt := -1
			for k := len(cur) - 1; k >= 1; k-- {
				if cur[k].isBreak {
					splitAt = k
					break
				}
			}
			if splitAt > 0 {
				lines = append(lines, cur[:splitAt])
				rem := append([]mathBox(nil), cur[splitAt:]...)
				cur = append(rem, it)
				curW = 0
				for _, r := range cur {
					curW += r.w
				}
				continue
			}
		}
		cur = append(cur, it)
		curW += it.w
	}
	if len(cur) > 0 {
		lines = append(lines, cur)
	}

	w.curY -= 4
	for _, ln := range lines {
		box := makeHListBox(ln)
		scale := 1.0
		if box.w > cw && box.w > 1 {
			scale = cw / box.w
		}
		drawW := box.w * scale
		asc := box.ascent * scale
		desc := box.descent * scale
		neededH := asc + desc + 4
		w.ensureSpace(neededH)
		baseY := w.curY - asc - 2
		startX := w.style.marginLeft + (cw-drawW)/2.0
		if scale < 0.999 {
			w.pageStream.WriteString(fmt.Sprintf("q %.4f 0 0 %.4f %.2f %.2f cm\n", scale, scale, startX, baseY))
			if box.draw != nil {
				box.draw(w, 0, 0, st.color)
			}
			w.pageStream.WriteString("Q\n")
		} else if box.draw != nil {
			box.draw(w, startX, baseY, st.color)
		}
		w.curY -= neededH + 4
	}
	w.curY -= 4
}

package bgm

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// A small writer for .xlsx files: text, numbers and column totals, which is all the export needs. Text is
// written as inline strings, which Excel never reads as a formula.

// sheet is one worksheet. A cell is nil (empty), a string, an int, an amount, a bold or a colTotal.
type sheet struct {
	name   string
	widths []float64
	rows   [][]any
	header int // index of the table's header row
	last   int // index of the table's last row, without the total
}

type (
	amount float64
	bold   string
	// colTotal sums its column from the row below the header to the last one. It follows Excel's filter.
	colTotal struct {
		value float64 // for viewers that do not calculate
		money bool
	}
)

// Indexes into cellXfs of xlsxStyles.
const (
	styleBold = iota + 1
	styleMoney
	styleBoldMoney
)

const (
	xmlHead    = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>` + "\n"
	xlsxMain   = `xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"`
	xlsxOffice = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	xlsxStyles = xmlHead + `<styleSheet ` + xlsxMain + `>` +
		`<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>` +
		`<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>` +
		`<borders count="1"><border><left/><right/><top/><bottom/><diagonal/></border></borders>` +
		`<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>` +
		`<cellXfs count="4"><xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>` +
		`<xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/>` +
		`<xf numFmtId="4" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>` + // 4 is #,##0.00
		`<xf numFmtId="4" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1" applyNumberFormat="1"/></cellXfs>` +
		`<cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`
)

func escape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s)) // a bytes.Buffer does not fail
	return b.String()
}

// column is the letter of the i-th column: 0 is A, 26 is AA.
func column(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

func number(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func (s sheet) xml(active bool) string {
	var b strings.Builder
	b.WriteString(xmlHead + `<worksheet ` + xlsxMain + `><sheetViews><sheetView workbookViewId="0"`)
	if active {
		b.WriteString(` tabSelected="1"`)
	}
	b.WriteString(`>`)
	if s.header == 0 { // with lines above the table, freezing them all could fill the window
		b.WriteString(`<pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/>`)
	}
	b.WriteString(`</sheetView></sheetViews><cols>`)
	for i, w := range s.widths {
		fmt.Fprintf(&b, `<col min="%d" max="%d" width="%s" customWidth="1"/>`, i+1, i+1, number(w))
	}
	b.WriteString(`</cols><sheetData>`)
	text := func(ref string, style int, v string) {
		fmt.Fprintf(&b, `<c r="%s" s="%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, ref, style, escape(v))
	}
	for r, row := range s.rows {
		fmt.Fprintf(&b, `<row r="%d">`, r+1)
		for c, cell := range row {
			ref := column(c) + strconv.Itoa(r+1)
			switch v := cell.(type) {
			case string:
				if v != "" {
					text(ref, 0, v)
				}
			case bold:
				text(ref, styleBold, string(v))
			case int:
				fmt.Fprintf(&b, `<c r="%s"><v>%d</v></c>`, ref, v)
			case amount:
				fmt.Fprintf(&b, `<c r="%s" s="%d"><v>%s</v></c>`, ref, styleMoney, number(float64(v)))
			case colTotal:
				style := styleBold
				if v.money {
					style = styleBoldMoney
				}
				fmt.Fprintf(&b, `<c r="%s" s="%d"><f>SUBTOTAL(109,%s%d:%s%d)</f><v>%s</v></c>`, ref, style,
					column(c), s.header+2, column(c), s.last+1, number(v.value))
			}
		}
		b.WriteString(`</row>`)
	}
	b.WriteString(`</sheetData>`)
	if s.last > s.header {
		fmt.Fprintf(&b, `<autoFilter ref="A%d:%s%d"/>`, s.header+1, column(len(s.rows[s.header])-1), s.last+1)
	}
	b.WriteString(`</worksheet>`)
	return b.String()
}

func writeXLSX(w io.Writer, sheets []sheet) error {
	const (
		pkg    = "http://schemas.openxmlformats.org/package/2006/"
		format = "application/vnd.openxmlformats-officedocument.spreadsheetml."
	)
	var types, book, rels strings.Builder
	files := [][2]string{}
	for i, s := range sheets {
		n := i + 1
		fmt.Fprintf(&types, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="%sworksheet+xml"/>`, n, format)
		fmt.Fprintf(&book, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, escape(s.name), n, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="%s/worksheet" Target="worksheets/sheet%d.xml"/>`, n, xlsxOffice, n)
		files = append(files, [2]string{fmt.Sprintf("xl/worksheets/sheet%d.xml", n), s.xml(i == 0)})
	}
	files = append([][2]string{
		{"[Content_Types].xml", xmlHead + `<Types xmlns="` + pkg + `content-types">` +
			`<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/>` +
			`<Override PartName="/xl/workbook.xml" ContentType="` + format + `sheet.main+xml"/>` +
			`<Override PartName="/xl/styles.xml" ContentType="` + format + `styles+xml"/>` + types.String() + `</Types>`},
		{"_rels/.rels", xmlHead + `<Relationships xmlns="` + pkg + `relationships"><Relationship Id="rId1" Type="` + xlsxOffice + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", xmlHead + `<workbook ` + xlsxMain + ` xmlns:r="` + xlsxOffice + `"><sheets>` + book.String() + `</sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", xmlHead + `<Relationships xmlns="` + pkg + `relationships">` + rels.String() +
			fmt.Sprintf(`<Relationship Id="rId%d" Type="%s/styles" Target="styles.xml"/>`, len(sheets)+1, xlsxOffice) + `</Relationships>`},
		{"xl/styles.xml", xlsxStyles},
	}, files...)
	z := zip.NewWriter(w)
	for _, f := range files {
		out, err := z.Create(f[0])
		if err != nil {
			return err
		}
		if _, err := io.WriteString(out, f[1]); err != nil {
			return err
		}
	}
	return z.Close()
}

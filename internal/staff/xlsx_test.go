package staff

import (
	"archive/zip"
	"bytes"
	"testing"
)

// workbook makes a small staff list the way Excel writes one: a title row,
// the headings, shared and inline strings, and a phone kept as a number.
func workbook(t *testing.T) []byte {
	t.Helper()
	parts := map[string]string{
		"xl/workbook.xml": `<?xml version="1.0"?><workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"
 xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>
 <sheet name="Xodimlar" sheetId="1" r:id="rId3"/><sheet name="Other" sheetId="2" r:id="rId4"/></sheets></workbook>`,
		"xl/_rels/workbook.xml.rels": `<?xml version="1.0"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
 <Relationship Id="rId4" Type="worksheet" Target="worksheets/sheet2.xml"/>
 <Relationship Id="rId3" Type="worksheet" Target="worksheets/sheet1.xml"/></Relationships>`,
		"xl/sharedStrings.xml": `<?xml version="1.0"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">
 <si><t>XODIMLAR RO'YXATI</t></si><si><t>№</t></si><si><t>Ism Familiya</t></si><si><t>Filial</t></si>
 <si><t>Lavozim</t></si><si><t>Telefon raqami</t></si><si><t>Izoh</t></si>
 <si><r><t>KAMRON </t></r><r><t>YUSUPOV</t></r></si><si><t>Novza</t></si><si><t>ACADEMIC SUPPORT / FULL</t></si></sst>`,
		"xl/worksheets/sheet1.xml": `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>
 <row r="1"><c r="A1" t="s"><v>0</v></c></row>
 <row r="3"><c r="A3" t="s"><v>1</v></c><c r="B3" t="s"><v>2</v></c><c r="C3" t="s"><v>3</v></c><c r="D3" t="s"><v>4</v></c>
  <c r="E3" t="s"><v>5</v></c><c r="F3" t="s"><v>6</v></c></row>
 <row r="4"><c r="A4"><v>1</v></c><c r="B4" t="s"><v>7</v></c><c r="C4" t="s"><v>8</v></c><c r="D4" t="s"><v>9</v></c>
  <c r="E4"><v>9.98901110001E11</v></c></row>
 <row r="5"><c r="A5"><v>2</v></c><c r="B5" t="inlineStr"><is><t> NODIRA   HOLMATOVA </t></is></c><c r="C5" t="inlineStr"><is><t>Buxoro</t></is></c>
  <c r="F5" t="inlineStr"><is><t>from March</t></is></c></row>
 <row r="6"><c r="A6"><v>3</v></c></row>
 <row r="7"><c r="B7" t="inlineStr"><is><t>BOTIR UMAROV</t></is></c></row>
</sheetData></worksheet>`,
		"xl/worksheets/sheet2.xml": `<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData/></worksheet>`,
	}
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	for name, body := range parts {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadList(t *testing.T) {
	data := workbook(t)
	rows, err := ReadList(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	want := []ListRow{
		{No: 1, Name: "KAMRON YUSUPOV", Branch: "Novza", Position: "ACADEMIC SUPPORT / FULL", Phone: "998901110001"},
		{No: 2, Name: "NODIRA HOLMATOVA", Branch: "Buxoro", Note: "from March"},
		{No: 4, Name: "BOTIR UMAROV"}, // no number: its place under the headings
	}
	if len(rows) != len(want) {
		t.Fatalf("rows: %+v", rows)
	}
	for i := range want {
		if rows[i] != want[i] {
			t.Errorf("row %d: %+v, want %+v", i, rows[i], want[i])
		}
	}
	if _, err := ReadList(bytes.NewReader([]byte("not a zip")), 9); err == nil {
		t.Error("not a workbook: read")
	}
}

package staff

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// The staff list is an Excel workbook the office keeps: its first sheet has
// a row of headings (№, Ism Familiya, Filial, Lavozim, Telefon raqami, Izoh,
// in Uzbek, or the same in English or Russian), then a person a row. This is
// the little of the format it needs, so no library comes in for one command.

// ListRow is a person on the staff list.
type ListRow struct {
	No       int32 // their number on the list (the row's, when the № column is empty)
	Name     string
	Branch   string
	Position string
	Phone    string
	Note     string
}

const maxSheetBytes = 32 << 20

// ReadList reads the staff list's first sheet.
func ReadList(r io.ReaderAt, size int64) ([]ListRow, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, fmt.Errorf("not an Excel workbook (.xlsx): %w", err)
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		files[f.Name] = f
	}
	sheet, err := firstSheet(files)
	if err != nil {
		return nil, err
	}
	var shared []string
	if f := files["xl/sharedStrings.xml"]; f != nil {
		if shared, err = sharedStrings(f); err != nil {
			return nil, err
		}
	}
	f := files[sheet]
	if f == nil {
		return nil, fmt.Errorf("the workbook has no %s", sheet)
	}
	rows, err := sheetRows(f, shared)
	if err != nil {
		return nil, err
	}
	return listRows(rows)
}

// firstSheet is the path of the workbook's first sheet.
func firstSheet(files map[string]*zip.File) (string, error) {
	var wb struct {
		Sheets []struct {
			RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := readXML(files["xl/workbook.xml"], &wb); err != nil {
		return "", fmt.Errorf("the workbook: %w", err)
	}
	if len(wb.Sheets) == 0 {
		return "", errors.New("the workbook has no sheets")
	}
	var rels struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := readXML(files["xl/_rels/workbook.xml.rels"], &rels); err != nil {
		return "", fmt.Errorf("the workbook's parts: %w", err)
	}
	for _, r := range rels.Rels {
		if r.ID == wb.Sheets[0].RID {
			if strings.HasPrefix(r.Target, "/") {
				return strings.TrimPrefix(r.Target, "/"), nil
			}
			return path.Join("xl", r.Target), nil
		}
	}
	return "", errors.New("the workbook doesn't say where its first sheet is")
}

// richText is a string cell: plain, or in runs of formatting.
type richText struct {
	T    string `xml:"t"`
	Runs []struct {
		T string `xml:"t"`
	} `xml:"r"`
}

func (t richText) String() string {
	if len(t.Runs) == 0 {
		return t.T
	}
	var b strings.Builder
	for _, r := range t.Runs {
		b.WriteString(r.T)
	}
	return b.String()
}

func sharedStrings(f *zip.File) ([]string, error) {
	var sst struct {
		Items []richText `xml:"si"`
	}
	if err := readXML(f, &sst); err != nil {
		return nil, fmt.Errorf("the workbook's strings: %w", err)
	}
	out := make([]string, len(sst.Items))
	for i, it := range sst.Items {
		out[i] = it.String()
	}
	return out, nil
}

var cellRef = regexp.MustCompile(`^([A-Z]+)([0-9]+)$`)

// sheetRows is the sheet's cells as text, a row each, by column letter.
func sheetRows(f *zip.File, shared []string) ([]map[string]string, error) {
	var ws struct {
		Rows []struct {
			Cells []struct {
				Ref    string   `xml:"r,attr"`
				Type   string   `xml:"t,attr"`
				Value  string   `xml:"v"`
				Inline richText `xml:"is"`
			} `xml:"c"`
		} `xml:"sheetData>row"`
	}
	if err := readXML(f, &ws); err != nil {
		return nil, fmt.Errorf("the sheet: %w", err)
	}
	out := make([]map[string]string, 0, len(ws.Rows))
	for _, row := range ws.Rows {
		cells := map[string]string{}
		for _, c := range row.Cells {
			m := cellRef.FindStringSubmatch(c.Ref)
			if m == nil {
				continue
			}
			var v string
			switch c.Type {
			case "s":
				i, err := strconv.Atoi(strings.TrimSpace(c.Value))
				if err != nil || i < 0 || i >= len(shared) {
					return nil, fmt.Errorf("cell %s points at no string", c.Ref)
				}
				v = shared[i]
			case "inlineStr":
				v = c.Inline.String()
			case "n", "":
				v = number(c.Value)
			default: // str (a formula's text), b, e
				v = c.Value
			}
			cells[m[1]] = strings.TrimSpace(v)
		}
		out = append(out, cells)
	}
	return out, nil
}

// number writes a number cell as the office typed it: a phone kept as a
// number is 998901234567, not 9.98901234567E+11.
func number(v string) string {
	v = strings.TrimSpace(v)
	f, err := strconv.ParseFloat(v, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return v
	}
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return v
}

// columns are the headings the list's columns are found by.
var columns = map[string][]string{
	"no":       {"№", "no", "n", "#", "t/r"},
	"name":     {"ism familiya", "ism", "familiya", "f.i.sh", "fish", "name", "full name", "фио", "имя"},
	"branch":   {"filial", "branch", "филиал"},
	"position": {"lavozim", "position", "должность"},
	"phone":    {"telefon raqami", "telefon", "phone", "телефон"},
	"note":     {"izoh", "note", "notes", "примечание"},
}

func heading(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.Trim(s, " .:"))), " ")
}

// listRows finds the headings and reads the people under them.
func listRows(rows []map[string]string) ([]ListRow, error) {
	for i, row := range rows {
		at := map[string]string{}
		for col, text := range row {
			h := heading(text)
			for field, names := range columns {
				for _, n := range names {
					if h == n {
						if _, ok := at[field]; !ok {
							at[field] = col
						}
					}
				}
			}
		}
		if at["name"] == "" || len(at) < 3 {
			continue
		}
		out := []ListRow{}
		for j, r := range rows[i+1:] {
			name := strings.Join(strings.Fields(r[at["name"]]), " ")
			if name == "" {
				continue
			}
			no := int32(j + 1) //nolint:gosec // a sheet's rows
			if n, err := strconv.ParseInt(strings.TrimSpace(r[at["no"]]), 10, 32); err == nil && n > 0 {
				no = int32(n)
			}
			out = append(out, ListRow{No: no, Name: name, Branch: oneSpace(r[at["branch"]]), Position: oneSpace(r[at["position"]]),
				Phone: strings.TrimSpace(r[at["phone"]]), Note: strings.TrimSpace(r[at["note"]])})
		}
		return out, nil
	}
	return nil, errors.New("the first sheet has no row of headings (№, Ism Familiya, Filial, Lavozim, Telefon raqami, Izoh)")
}

func readXML(f *zip.File, v any) error {
	if f == nil {
		return errors.New("missing")
	}
	if f.UncompressedSize64 > maxSheetBytes {
		return errors.New("too large")
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }()
	return xml.NewDecoder(io.LimitReader(rc, maxSheetBytes)).Decode(v)
}

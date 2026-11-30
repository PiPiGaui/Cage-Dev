package workbench

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
)

// OOXML text-only preview: never load external relationships or run a macro.
// Limit inflated XML bytes and rendered cells; allow download of the original.
const officeXMLBudget = 16 << 20

type officePackage struct {
	archive *zip.Reader
	budget  int64
}

func (p *officePackage) tokens(name string, visit func(xml.Token) error) error {
	f, e := p.archive.Open(name)
	if e != nil {
		return e
	}
	defer f.Close()
	rd := &io.LimitedReader{R: f, N: p.budget + 1}
	before := rd.N
	dec := xml.NewDecoder(rd)
	for {
		t, e := dec.Token()
		used := before - rd.N
		if used > p.budget {
			return &fileProblem{413, "此文档过大，建议下载原文件。"}
		}
		if e == io.EOF {
			p.budget -= used
			return nil
		}
		if e != nil {
			return fs.ErrInvalid
		}
		if e = visit(t); e != nil {
			return e
		}
	}
}
func attr(e xml.StartElement, k string) string {
	for _, a := range e.Attr {
		if a.Name.Local == k {
			return a.Value
		}
	}
	return ""
}
func previewPhoneOffice(f *os.File, st fs.FileInfo, index int) (any, error) {
	return readPhoneOfficePart(f, st.Size(), st.Name(), index)
}

func readPhoneOfficePart(input io.ReaderAt, size int64, name string, index int) (map[string]any, error) {
	z, err := zip.NewReader(input, size)
	if err != nil {
		return nil, &fileProblem{415, "这不是可预览的 Office 文档。"}
	}
	p := officePackage{z, officeXMLBudget}
	ext := strings.ToLower(path.Ext(name))
	names := []string{}
	members := []string{}
	switch ext {
	case ".docx":
		names = []string{"正文"}
		members = []string{"word/document.xml"}
	case ".pptx":
		var slides []int
		for _, v := range z.File {
			if s, yes := strings.CutPrefix(v.Name, "ppt/slides/slide"); yes {
				if n, e := strconv.Atoi(strings.TrimSuffix(s, ".xml")); e == nil && n > 0 && s == strconv.Itoa(n)+".xml" {
					slides = append(slides, n)
				}
			}
		}
		sort.Ints(slides)
		for _, n := range slides {
			names = append(names, fmt.Sprintf("幻灯片 %d", n))
			members = append(members, fmt.Sprintf("ppt/slides/slide%d.xml", n))
		}
	case ".xlsx":
		rel := map[string]string{}
		err = p.tokens("xl/_rels/workbook.xml.rels", func(t xml.Token) error {
			if e, ok := t.(xml.StartElement); ok && e.Name.Local == "Relationship" && attr(e, "TargetMode") != "External" {
				name := attr(e, "Target")
				if strings.HasPrefix(name, "/") {
					name = strings.TrimPrefix(name, "/")
				} else {
					name = path.Join("xl", name)
				}
				if strings.HasPrefix(name, "xl/worksheets/") && fs.ValidPath(name) {
					rel[attr(e, "Id")] = name
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		err = p.tokens("xl/workbook.xml", func(t xml.Token) error {
			if e, ok := t.(xml.StartElement); ok && e.Name.Local == "sheet" {
				if target := rel[attr(e, "id")]; target != "" {
					names = append(names, attr(e, "name"))
					members = append(members, target)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	default:
		return nil, fs.ErrInvalid
	}
	if index < 0 || index >= len(members) {
		return nil, fs.ErrInvalid
	}
	rows := [][]string{}
	var truncated bool
	if ext == ".xlsx" {
		ss := []string{}
		var val strings.Builder
		active := false
		if e := p.tokens("xl/sharedStrings.xml", func(t xml.Token) error {
			switch e := t.(type) {
			case xml.StartElement:
				if e.Name.Local == "si" {
					val.Reset()
				}
				if e.Name.Local == "t" {
					active = true
				}
			case xml.CharData:
				if active {
					val.Write(e)
				}
			case xml.EndElement:
				if e.Name.Local == "t" {
					active = false
				}
				if e.Name.Local == "si" {
					ss = append(ss, val.String())
				}
			}
			return nil
		}); e != nil && !os.IsNotExist(e) {
			return nil, e
		}
		var row []string
		var typ string
		col := 0
		inVal := false
		err = p.tokens(members[index], func(t xml.Token) error {
			switch e := t.(type) {
			case xml.StartElement:
				switch e.Name.Local {
				case "row":
					row = []string{}
				case "c":
					typ = attr(e, "t")
					col = 0
					for _, c := range attr(e, "r") {
						if c < 'A' || c > 'Z' || col > 256 {
							break
						}
						col = col*26 + int(c-'A') + 1
					}
					val.Reset()
				case "v", "t":
					inVal = true
				}
			case xml.CharData:
				if inVal {
					val.Write(e)
				}
			case xml.EndElement:
				switch e.Name.Local {
				case "v", "t":
					inVal = false
				case "c":
					s := val.String()
					if typ == "s" {
						n, e := strconv.Atoi(s)
						if e == nil && n >= 0 && n < len(ss) {
							s = ss[n]
						}
					}
					if col == 0 {
						col = len(row) + 1
					}
					if col <= 128 && len(rows) < 1500 {
						for len(row) < col {
							row = append(row, "")
						}
						row[col-1] = s
					} else {
						truncated = true
					}
				case "row":
					if len(rows) < 1500 {
						rows = append(rows, row)
					} else {
						truncated = true
					}
				}
			}
			return nil
		})
	} else {
		var line strings.Builder
		active := false
		err = p.tokens(members[index], func(t xml.Token) error {
			switch e := t.(type) {
			case xml.StartElement:
				if e.Name.Local == "p" {
					line.Reset()
				}
				if e.Name.Local == "t" {
					active = true
				}
			case xml.CharData:
				if active {
					line.Write(e)
				}
			case xml.EndElement:
				if e.Name.Local == "t" {
					active = false
				}
				if e.Name.Local == "p" {
					if len(rows) < 2000 {
						rows = append(rows, []string{line.String()})
					} else {
						truncated = true
					}
				}
			}
			return nil
		})
	}
	if err != nil {
		return nil, err
	}
	count := 0
	for n, row := range rows {
		for _, c := range row {
			count += len(c) + 8
		}
		if count > 1<<20 {
			rows = rows[:n]
			truncated = true
			break
		}
	}
	return map[string]any{"parts": names, "rows": rows, "truncated": truncated, "table": ext == ".xlsx"}, nil
}

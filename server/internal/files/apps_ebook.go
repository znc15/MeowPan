package files

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/meowpan/server/internal/domain"
)

type bookChapter struct {
	Title string `json:"title"`
	Text  string `json:"text"`
}

// Read the spine in publication order. Only text is returned to the browser;
// XHTML links, scripts, CSS, and remote resources are never rendered.
func (s *Service) ebook(r *http.Request) (any, error) {
	ctx := r.Context()
	o, ae := s.appObject(ctx, domain.PrincipalFromContext(ctx).UserID, r.PathValue("id"))
	if ae != nil {
		return nil, ae
	}
	if !strings.EqualFold(path.Ext(o.node.DisplayName), ".epub") {
		return nil, errInvalid("请选择 ePub 文件")
	}
	z, err := o.zipReader(ctx)
	if err != nil {
		return nil, err
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		files[f.Name] = f
	}
	budget := 8 << 20
	read := func(key string) ([]byte, error) {
		f := files[key]
		if f == nil || f.UncompressedSize64 > uint64(min(2<<20, budget)) {
			return nil, errInvalid("电子书内容缺失或超过阅读上限")
		}
		rc, err := f.Open()
		if err != nil {
			return nil, errInvalid("电子书解压失败")
		}
		defer rc.Close()
		data, err := io.ReadAll(io.LimitReader(rc, int64(budget+1)))
		if err != nil || len(data) > budget {
			return nil, errInvalid("电子书内容无效")
		}
		budget -= len(data)
		return data, nil
	}
	var container struct {
		Files []struct {
			Path string `xml:"full-path,attr"`
		} `xml:"rootfiles>rootfile"`
	}
	b, err := read("META-INF/container.xml")
	if err != nil || xml.Unmarshal(b, &container) != nil || len(container.Files) == 0 {
		return nil, errInvalid("电子书目录无效")
	}
	opf := container.Files[0].Path
	b, err = read(opf)
	var book struct {
		Title    string `xml:"metadata>title"`
		Author   string `xml:"metadata>creator"`
		Manifest []struct {
			ID   string `xml:"id,attr"`
			Href string `xml:"href,attr"`
		} `xml:"manifest>item"`
		Spine []struct {
			ID string `xml:"idref,attr"`
		} `xml:"spine>itemref"`
	}
	if err != nil || xml.Unmarshal(b, &book) != nil || len(book.Spine) > 500 {
		return nil, errInvalid("电子书章节索引无效或超过 500 章")
	}
	index := map[string]string{}
	for _, item := range book.Manifest {
		u, err := url.Parse(item.Href)
		if err == nil && !u.IsAbs() {
			index[item.ID] = path.Join(path.Dir(opf), u.Path)
		}
	}
	var chapters []bookChapter
	for _, ref := range book.Spine {
		b, err = read(index[ref.ID])
		if err != nil {
			return nil, err
		}
		ch := chapterText(b)
		if ch.Text != "" {
			chapters = append(chapters, ch)
		}
	}
	if len(chapters) == 0 {
		return nil, errInvalid("没有可阅读的文字章节")
	}
	return map[string]any{"title": book.Title, "author": book.Author, "chapters": chapters}, nil
}

func chapterText(b []byte) bookChapter {
	d := xml.NewDecoder(bytes.NewReader(b))
	d.Strict = false
	d.AutoClose = xml.HTMLAutoClose
	var title, body strings.Builder
	var inBody, inTitle bool
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch strings.ToLower(t.Name.Local) {
			case "title":
				inTitle = true
			case "body":
				inBody = true
			case "script", "style", "svg", "noscript":
				_ = d.Skip()
			case "br", "p", "h1", "h2", "h3", "li", "div", "tr":
				body.WriteByte('\n')
			}
		case xml.EndElement:
			switch strings.ToLower(t.Name.Local) {
			case "title":
				inTitle = false
			case "body":
				inBody = false
			}
		case xml.CharData:
			if inTitle {
				title.Write(t)
			}
			if inBody {
				body.Write(t)
			}
		}
	}
	return bookChapter{strings.TrimSpace(title.String()), strings.TrimSpace(html.UnescapeString(body.String()))}
}

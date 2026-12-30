package testutil

import (
	"archive/zip"
	"bytes"
	"fmt"
	"html"
	"strings"
	"testing"
)

// Book is what a made-up e-book or PDF says about itself. What is empty it does not say.
type Book struct {
	Title       string
	Authors     []string
	Description string
	// Cover is the image of an EPUB, whatever its bytes are.
	Cover string
}

// EPUB returns a small EPUB that says this about itself.
func EPUB(tb testing.TB, book Book) string {
	tb.Helper()

	var said, manifest strings.Builder

	element := func(name, text string) {
		if text != "" {
			fmt.Fprintf(&said, "<dc:%[1]s>%[2]s</dc:%[1]s>", name, html.EscapeString(text))
		}
	}
	element("title", book.Title)
	element("description", book.Description)

	for _, author := range book.Authors {
		element("creator", author)
	}

	files := [][2]string{{"mimetype", "application/epub+zip"}, {
		"META-INF/container.xml",
		`<container xmlns="urn:oasis:names:tc:opendocument:xmlns:container" version="1.0"><rootfiles>` +
			`<rootfile full-path="book.opf" media-type="application/oebps-package+xml"/></rootfiles></container>`,
	}}

	if book.Cover != "" {
		manifest.WriteString(`<item id="cover" href="cover.jpg" media-type="image/jpeg" properties="cover-image"/>`)

		files = append(files, [2]string{"cover.jpg", book.Cover})
	}

	files = append(files, [2]string{
		"book.opf",
		`<package xmlns="http://www.idpf.org/2007/opf" version="3.0">` +
			`<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">` + said.String() + `</metadata>` +
			`<manifest>` + manifest.String() + `</manifest></package>`,
	})

	var archive bytes.Buffer

	writer := zip.NewWriter(&archive)

	for _, file := range files {
		entry, err := writer.Create(file[0])
		if err != nil {
			tb.Fatalf("making an EPUB: %v", err)
		}

		if _, err := entry.Write([]byte(file[1])); err != nil {
			tb.Fatalf("making an EPUB: %v", err)
		}
	}

	if err := writer.Close(); err != nil {
		tb.Fatalf("making an EPUB: %v", err)
	}

	return archive.String()
}

// FB2 returns a small FB2 that says this about itself. Its description is a piece of FB2, in which tags count.
func FB2(book Book) string {
	var said strings.Builder

	for _, author := range book.Authors {
		fmt.Fprintf(&said, "<author><nickname>%s</nickname></author>", html.EscapeString(author))
	}

	return `<?xml version="1.0" encoding="utf-8"?>` +
		`<FictionBook xmlns="http://www.gribuser.ru/xml/fictionbook/2.0"><description><title-info>` + said.String() +
		`<book-title>` + html.EscapeString(book.Title) + `</book-title><annotation>` + book.Description +
		`</annotation></title-info></description><body><section><p>Text</p></section></body></FictionBook>`
}

// PDF returns a PDF of one empty page that says this about itself, in ASCII without brackets and backslashes.
func PDF(book Book) string {
	var info strings.Builder

	for _, entry := range [][2]string{
		{"Title", book.Title}, {"Author", strings.Join(book.Authors, ", ")}, {"Subject", book.Description},
	} {
		if entry[1] != "" {
			fmt.Fprintf(&info, "/%s (%s) ", entry[0], entry[1])
		}
	}

	var file strings.Builder

	file.WriteString("%PDF-1.4\n")

	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 100] /Resources << >> >>",
		"<< " + info.String() + ">>",
	}
	places := make([]int, len(objects))

	for i, object := range objects {
		places[i] = file.Len()
		fmt.Fprintf(&file, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}

	table := file.Len()
	fmt.Fprintf(&file, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)

	for _, place := range places {
		fmt.Fprintf(&file, "%010d 00000 n \n", place)
	}

	fmt.Fprintf(&file, "trailer\n<< /Size %d /Root 1 0 R /Info 4 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1, table)

	return file.String()
}

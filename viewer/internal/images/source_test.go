package images

import "testing"

func TestSniffSourceImage(t *testing.T) {
	svg := `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"/>`
	cases := []struct {
		name string
		body string
		mime string
	}{
		{"SVG", svg, "image/svg+xml"},
		{"SVG with BOM", "\xef\xbb\xbf" + svg, "image/svg+xml"},
		{"PNG", "\x89PNG\r\n\x1a\n", "image/png"},
		{"GIF", "GIF89a", "image/gif"},
		{"BMP", "BM", "image/bmp"},
		{"ICO", "\x00\x00\x01\x00", "image/x-icon"},
		{"AVIF compatible brand", "\x00\x00\x00\x14ftypmif1\x00\x00\x00\x00avif", "image/avif"},
		{"HTML containing SVG", "<html>" + svg + "</html>", ""},
		{"Unrelated ISO media", "\x00\x00\x00\x14ftypmif1\x00\x00\x00\x00heic", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mime, err := sniffSourceImage([]byte(c.body))
			if mime != c.mime || (err != nil) != (c.mime == "") {
				t.Fatalf("sniffSourceImage = %q, %v, want %q", mime, err, c.mime)
			}
		})
	}
	if _, err := sniffProductImage([]byte(svg)); err == nil {
		t.Fatal("stored product image classifier accepted SVG")
	}
}

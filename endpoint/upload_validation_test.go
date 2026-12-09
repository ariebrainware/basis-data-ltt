package endpoint

import "testing"

func TestSafeUploadName(t *testing.T) {
	cases := map[string]string{
		"report final.pdf":   "report_final.pdf",
		"../../etc/passwd":   "passwd",
		`..\..\win.ini`:      "win.ini",
		"scan (1).jpg":       "scan_1_.jpg",
		"<svg onload=x>.png": "svg_onload_x_.png",
		"":                   "attachment",
		"..":                 "attachment",
	}
	for in, want := range cases {
		if got := safeUploadName(in); got != want {
			t.Errorf("safeUploadName(%q) = %q, want %q", in, got, want)
		}
		if _, err := sanitizeAttachmentFilename("1_" + safeUploadName(in)); err != nil {
			t.Errorf("stored name for %q would not be downloadable: %v", in, err)
		}
	}
}

func TestIsAllowedPatientAttachmentType(t *testing.T) {
	pdf := []byte("%PDF-1.7\n")
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 0}
	docx := []byte{'P', 'K', 0x03, 0x04, 0}
	doc := []byte{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)
	html := []byte("<html><script>alert(1)</script></html>")

	allowed := []struct {
		name string
		head []byte
	}{{"a.pdf", pdf}, {"a.PNG", png}, {"a.docx", docx}, {"a.doc", doc}}
	for _, c := range allowed {
		if !isAllowedPatientAttachmentType(c.name, c.head) {
			t.Errorf("%s should be allowed", c.name)
		}
	}
	rejected := []struct {
		name string
		head []byte
	}{{"a.svg", svg}, {"a.html", html}, {"a.png", html}, {"a.pdf", svg}, {"a.docx", html}, {"a", pdf}}
	for _, c := range rejected {
		if isAllowedPatientAttachmentType(c.name, c.head) {
			t.Errorf("%s with %q... should be rejected", c.name, c.head[:4])
		}
	}
}

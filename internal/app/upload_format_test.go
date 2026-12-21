package app

import "testing"

func TestSupportedUploadFilename(t *testing.T) {
	allowed := []string{"deck.pptx", "DECK.PPTX", "macro.pptm", "show.ppsx", "tpl.potx", `C:\dir\dir.with.dots\deck.pptm`}
	for _, name := range allowed {
		if !SupportedUploadFilename(name) {
			t.Errorf("SupportedUploadFilename(%q) = false, want true", name)
		}
	}
	rejected := []string{"", "deck", "deck.pdf", "deck.doc", "deck.pptx.exe", "pptx", "deck.ppt"}
	for _, name := range rejected {
		if SupportedUploadFilename(name) {
			t.Errorf("SupportedUploadFilename(%q) = true, want false", name)
		}
	}
}

func TestPresentationContentType(t *testing.T) {
	cases := map[string]string{
		"a.pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
		"a.pptm": "application/vnd.ms-powerpoint.presentation.macroEnabled.12",
		"a.ppsx": "application/vnd.openxmlformats-officedocument.presentationml.slideshow",
		"a.potx": "application/vnd.openxmlformats-officedocument.presentationml.template",
		"a.bin":  "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	}
	for name, want := range cases {
		if got := PresentationContentType(name); got != want {
			t.Errorf("PresentationContentType(%q) = %q, want %q", name, got, want)
		}
	}
}

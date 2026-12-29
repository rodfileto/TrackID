//go:build ocrsample

package assist

import (
	"context"
	"os"
	"testing"
)

// TestTesseractSample reads the image ASSIST_OCR_SAMPLE names, to try Tesseract on a real
// document: ASSIST_OCR_SAMPLE=page.png go test -tags ocrsample ./assist -run TestTesseractSample -v
//
// It is a tool run by hand, not a test of the code: the ocrsample tag keeps it out of go test ./...,
// where it could only be skipped, and CI takes a skipped test for a failure (.github/workflows/ci.yml).
// Asked for by the tag, it fails rather than skips when it has no image or no Tesseract.
func TestTesseractSample(t *testing.T) {
	path := os.Getenv("ASSIST_OCR_SAMPLE")
	if path == "" {
		t.Fatal("ASSIST_OCR_SAMPLE not set: the image to read")
	}
	tess, ok := NewTesseract("por")
	if !ok {
		t.Fatal("tesseract not installed")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text, conf, err := tess.ReadConfidence(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("confidence %.0f%%\n%s", conf, text)
}

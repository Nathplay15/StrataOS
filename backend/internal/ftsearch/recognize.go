package ftsearch

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// OCRAvailable reports whether the "Text recognition" component is
// installed (images and scanned PDFs can be read).
func OCRAvailable() bool { return ocrAvailable() }

// RecognizeFile reads the text of one private document (a PDF or an image)
// for an app of the NAS: the digital text of a PDF, or what OCR finds in a
// scan or a photo. The tools run sandboxed exactly as for the search index,
// and nothing is written to the OCR cache: the text of private papers must
// not land in a shared folder of the index.
func RecognizeFile(path string) (text string, err error) {
	defer func() {
		if r := recover(); r != nil {
			text, err = "", fmt.Errorf("extractor crashed: %v", r)
		}
	}()
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", extractError("not a regular file")
	}
	switch ext := strings.ToLower(filepath.Ext(path)); {
	case ext == ".pdf":
		text, err := pdfText(f, info)
		if err != nil {
			return "", err
		}
		if !pdfNeedsOCR(text) || !ocrAvailable() || !ocrState.raster {
			return text, nil
		}
		ocr, err := ocrPdf(f)
		if err != nil || len(strings.Fields(ocr)) <= len(strings.Fields(text)) {
			return text, nil
		}
		return ocr, nil
	case imageExt[ext]:
		if !ocrAvailable() {
			return "", extractError("OCR not installed")
		}
		return ocrRun("stdin", "", f)
	}
	return "", extractError("unsupported file type")
}

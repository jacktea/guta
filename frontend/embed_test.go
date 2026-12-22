package frontend_test

import (
	"io/fs"
	"testing"

	"github.com/jacktea/gota/frontend"
)

func TestDistFSEmbedsOfflinePDFJSAssets(t *testing.T) {
	dist := frontend.DistFS()
	for _, path := range []string{
		"index.html",
		"pdfjs/pdf.worker.min.mjs",
		"pdfjs/cmaps/Adobe-GB1-UCS2.bcmap",
		"pdfjs/standard_fonts/LiberationSans-Regular.ttf",
	} {
		info, err := fs.Stat(dist, path)
		if err != nil {
			t.Fatalf("embedded dist missing %s: %v", path, err)
		}
		if info.IsDir() || info.Size() == 0 {
			t.Fatalf("embedded dist %s is empty/dir", path)
		}
	}
}

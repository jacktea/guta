package desktop

import (
	"fmt"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/jacktea/guta/resources"
)

var (
	appMarkOnce sync.Once
	appMarkBmp  *ui.Bitmap
)

// AppIconPNG returns the embedded Guta icon used for window/taskbar icons.
func AppIconPNG() []byte {
	return resources.LogoMarkPNG
}

// appMark returns the shared native bitmap for the Guta logo mark.
// Decode once outside the view; ui.Image reuses the bitmap at any size.
func appMark() *ui.Bitmap {
	appMarkOnce.Do(func() {
		bmp, err := ui.DecodeBitmapScaled(resources.LogoMarkPNG, 128)
		if err != nil {
			panic(fmt.Sprintf("desktop: decode app logo mark: %v", err))
		}
		appMarkBmp = bmp
	})
	return appMarkBmp
}

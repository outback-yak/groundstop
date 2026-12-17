package guest

import (
	"encoding/base64"
	"fmt"
	"net/http"
)

// Bounds on the images a user attaches to a message (docs/API.md). They are
// the user's, not the guest's, but a message with them crosses the same
// channel and must not be able to fill the host's memory.
const (
	MaxImages     = 8
	MaxImageBytes = 5 << 20
)

// ImageTypes are the kinds of image a message may carry.
var ImageTypes = []string{"image/png", "image/jpeg", "image/gif", "image/webp"}

// ErrImageTooLarge means an image, or the number of them, is over the bounds.
var ErrImageTooLarge = fmt.Errorf("a message takes at most %d images of at most %d MiB each", MaxImages, MaxImageBytes>>20)

// CheckImages checks the images of one message: their number, their kind,
// that their data is base64 of at most MaxImageBytes, and that the bytes
// are the kind of image they say they are. A failure on size is
// ErrImageTooLarge.
func CheckImages(images []Image) error {
	if len(images) > MaxImages {
		return ErrImageTooLarge
	}
	for i, im := range images {
		known := false
		for _, t := range ImageTypes {
			known = known || im.Mime == t
		}
		if !known {
			return fmt.Errorf("image %d: the type must be one of image/png, image/jpeg, image/gif or image/webp", i+1)
		}
		if base64.StdEncoding.DecodedLen(len(im.Data)) > MaxImageBytes+3 {
			return ErrImageTooLarge
		}
		data, err := base64.StdEncoding.DecodeString(im.Data)
		if err != nil {
			return fmt.Errorf("image %d: the data is not base64", i+1)
		}
		if len(data) > MaxImageBytes {
			return ErrImageTooLarge
		}
		if len(data) == 0 {
			return fmt.Errorf("image %d is empty", i+1)
		}
		if got := http.DetectContentType(data); got != im.Mime {
			return fmt.Errorf("image %d says it is %s, but its bytes are %s", i+1, im.Mime, got)
		}
	}
	return nil
}

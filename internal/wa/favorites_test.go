package wa

import (
	"errors"
	"testing"

	"go.mau.fi/whatsmeow"
)

func TestVerifiedStickerAcceptsOnlyAPlaintextHashMismatch(t *testing.T) {
	webp := []byte("RIFF\x10\x00\x00\x00WEBPVP8X....")
	if got, err := verifiedSticker(webp, whatsmeow.ErrInvalidMediaSHA256); err != nil || string(got) != string(webp) {
		t.Fatalf("mismatched favorite ID was rejected: %q, %v", got, err)
	}
	for _, tc := range []struct {
		name string
		data []byte
		err  error
	}{
		{"not a webp", []byte("<html>not a sticker</html>"), whatsmeow.ErrInvalidMediaSHA256},
		{"no data", nil, whatsmeow.ErrInvalidMediaSHA256},
		{"bad MAC", webp, whatsmeow.ErrInvalidMediaHMAC},
		{"bad encrypted hash", webp, whatsmeow.ErrInvalidMediaEncSHA256},
		{"expired", nil, whatsmeow.ErrMediaDownloadFailedWith410},
	} {
		if _, err := verifiedSticker(tc.data, tc.err); !errors.Is(err, tc.err) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.err)
		}
	}
}

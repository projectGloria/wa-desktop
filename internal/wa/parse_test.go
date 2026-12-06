package wa

import (
	"encoding/binary"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestParseLiveMessageEdit(t *testing.T) {
	chat, _ := types.ParseJID("12345@s.whatsapp.net")
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: chat},
			ID:            "edit-wrapper-id",
			Timestamp:     time.Unix(1700000000, 0),
		},
		Message: &waE2E.Message{
			ProtocolMessage: &waE2E.ProtocolMessage{
				Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
				Key: &waCommon.MessageKey{
					ID: proto.String("orig-msg-id"),
				},
				EditedMessage: &waE2E.Message{
					Conversation: proto.String("edited body"),
				},
			},
		},
	}
	msg, _, _, preview, ok := parseMessageEvent(evt)
	if !ok {
		t.Fatal("expected MESSAGE_EDIT to parse")
	}
	if msg.ID != "orig-msg-id" || !msg.Edited || msg.Body != "edited body" || preview != "edited body" {
		t.Fatalf("unexpected parsed edit: msg=%+v preview=%q", msg, preview)
	}
}

func makeOggPage(granule uint64, payload []byte) []byte {
	hdr := make([]byte, 28)
	copy(hdr[0:4], "OggS")
	binary.LittleEndian.PutUint64(hdr[6:14], granule)
	hdr[26] = 1
	hdr[27] = byte(len(payload))
	return append(hdr, payload...)
}

func TestOggOpusDurationSec(t *testing.T) {
	p1 := makeOggPage(0, []byte("OpusHead\x01\x01"))
	p2 := makeOggPage(48000*5, []byte("OggS-fake-payload"))
	p3 := makeOggPage(^uint64(0), []byte{1, 2, 3})
	data := append(append(p1, p2...), p3...)

	sec, ok := oggOpusDurationSec(data)
	if !ok || sec != 5 {
		t.Fatalf("expected 5s duration, got %ds (ok=%v)", sec, ok)
	}
}

func TestExtractQuotedThumbnailWrapped(t *testing.T) {
	q := &waE2E.Message{
		EphemeralMessage: &waE2E.FutureProofMessage{
			Message: &waE2E.Message{
				ImageMessage: &waE2E.ImageMessage{
					JPEGThumbnail: []byte{0xff, 0xd8, 0xff},
				},
			},
		},
	}
	got := extractQuotedThumbnail(q)
	if len(got) != 3 {
		t.Fatalf("expected 3-byte quoted thumb, got %d bytes", len(got))
	}
}

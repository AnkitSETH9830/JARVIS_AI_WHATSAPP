package whatsapp

import (
	"strings"
	"testing"

	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestExtractInteractiveSelectionIDs(t *testing.T) {
	cases := []struct {
		name string
		msg  *waProto.Message
		want string
	}{
		{
			name: "native_flow single_select",
			msg: &waProto.Message{
				InteractiveResponseMessage: &waProto.InteractiveResponseMessage{
					InteractiveResponseMessage: &waProto.InteractiveResponseMessage_NativeFlowResponseMessage_{
						NativeFlowResponseMessage: &waProto.InteractiveResponseMessage_NativeFlowResponseMessage{
							Name:       proto.String("single_select"),
							ParamsJSON: proto.String(`{"id":"prismx:cat:privacy"}`),
						},
					},
				},
			},
			want: "prismx:cat:privacy",
		},
		{
			name: "list response",
			msg: &waProto.Message{
				ListResponseMessage: &waProto.ListResponseMessage{
					Title: proto.String("Privacy & Vanish"),
					SingleSelectReply: &waProto.ListResponseMessage_SingleSelectReply{
						SelectedRowID: proto.String("prismx:item:1"),
					},
				},
			},
			want: "prismx:item:1",
		},
		{
			name: "buttons response",
			msg: &waProto.Message{
				ButtonsResponseMessage: &waProto.ButtonsResponseMessage{
					SelectedButtonID: proto.String("prismx:cmd:status"),
				},
			},
			want: "prismx:cmd:status",
		},
		{
			name: "template button reply",
			msg: &waProto.Message{
				TemplateButtonReplyMessage: &waProto.TemplateButtonReplyMessage{
					SelectedID: proto.String("prismx:home"),
				},
			},
			want: "prismx:home",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, media := extractMessageInfo(&events.Message{Message: tc.msg})
			if got != tc.want || media != "" {
				t.Fatalf("got (%q, %q), want (%q, \"\")", got, media, tc.want)
			}
		})
	}
}

func TestAudioMimeAndExtMapping(t *testing.T) {
	if got := extForAudioMime("audio/ogg; codecs=opus"); got != ".ogg" {
		t.Fatalf("got %q, want .ogg", got)
	}
	if got := extForAudioMime("audio/mp4"); got != ".m4a" {
		t.Fatalf("got %q, want .m4a", got)
	}
	if got := extForAudioMime("audio/mpeg"); got != ".mp3" {
		t.Fatalf("got %q, want .mp3", got)
	}
	if got := audioMimeForExt(".ogg"); got != "audio/ogg; codecs=opus" {
		t.Fatalf("got %q, want audio/ogg; codecs=opus", got)
	}
	if got := audioMimeForExt(".mp3"); got != "audio/mpeg" {
		t.Fatalf("got %q, want audio/mpeg", got)
	}
	if got := audioMimeForExt(".m4a"); got != "audio/mp4" {
		t.Fatalf("got %q, want audio/mp4", got)
	}
}

func TestFormatPrivateAntiDeleteAlert(t *testing.T) {
	out := formatPrivateAntiDeleteAlert("College Announcements", "Rahul", "919876543210", "original secret", true, []string{"edited decoy"})
	for _, want := range []string{"Group/Community: *College Announcements*", "Rahul (+919876543210)", "original secret", "Edit trail:", "edited decoy"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in alert:\n%s", want, out)
		}
	}
}

func TestFormatPrivateEditAlert(t *testing.T) {
	out := formatPrivateEditAlert("Study Group", "Amit", "919111111111", "meet at 5pm", "meet at 7pm", true, []string{"meet at 6pm", "meet at 7pm"})
	for _, want := range []string{"*[Message Edited]*", "Group/Community: *Study Group*", "Amit (+919111111111)", "Before:", "meet at 5pm", "After:", "meet at 7pm", "Full edit trail:"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in edit alert:\n%s", want, out)
		}
	}
}

func TestUnwrapViewOnceVariants(t *testing.T) {
	// ViewOnceMessageV2Extension with voice note
	extMsg := &waProto.Message{
		ViewOnceMessageV2Extension: &waProto.FutureProofMessage{
			Message: &waProto.Message{
				AudioMessage: &waProto.AudioMessage{Mimetype: proto.String("audio/ogg; codecs=opus"), PTT: proto.Bool(true)},
			},
		},
	}
	img, vid, aud, isVO := unwrapViewOnce(extMsg)
	if !isVO || aud == nil || img != nil || vid != nil {
		t.Fatalf("expected ViewOnceMessageV2Extension audio, got img=%v vid=%v aud=%v isVO=%v", img, vid, aud, isVO)
	}
	txt, media := extractMessageInfo(&events.Message{Message: extMsg})
	if txt != "[View-Once Audio]" || media != "audio" {
		t.Fatalf("extractMessageInfo got (%q, %q), want ([View-Once Audio], audio)", txt, media)
	}

	// Direct ViewOnce flag on ImageMessage
	directImg := &waProto.Message{
		ImageMessage: &waProto.ImageMessage{ViewOnce: proto.Bool(true), Caption: proto.String("secret")},
	}
	img, _, _, isVO = unwrapViewOnce(directImg)
	if !isVO || img == nil {
		t.Fatalf("expected direct ViewOnce ImageMessage")
	}

	// Regular non-view-once image must return isVO=false
	normalImg := &waProto.Message{ImageMessage: &waProto.ImageMessage{}}
	if _, _, _, isVO = unwrapViewOnce(normalImg); isVO {
		t.Fatalf("expected normal ImageMessage to return isVO=false")
	}
}

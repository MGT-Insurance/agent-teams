package telegram

// What one Telegram message holds: the owner's own words apart from everything
// else, and the file if there is one. A port of describeMessage in
// Dispatcher's src/services/owner-message-describe.ts. Every field is
// untrusted.

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mgt-insurance/agent-teams/internal/ownermsg"
)

// replyExcerptMax is the most characters of a replied-to message that travel
// with a reply.
const replyExcerptMax = 300

type rawObject = map[string]any

// envelopeFields are the fields every message may carry; anything else is
// content.
var envelopeFields = fieldSet(`message_id message_thread_id is_topic_message from sender_chat sender_boost_count
	sender_business_bot sender_tag date edit_date chat business_connection_id forward_origin
	is_automatic_forward via_bot reply_to_message external_reply quote reply_to_story
	reply_to_checklist_task_id media_group_id author_signature text entities caption caption_entities
	link_preview_options show_caption_above_media has_protected_content has_media_spoiler
	is_from_offline is_paid_post paid_star_count effect_id direct_messages_topic suggested_post_info
	reply_markup`)

// serviceFields are the fields of a service message: the chat telling what
// happened, not a message from a person.
var serviceFields = fieldSet(`forum_topic_created forum_topic_edited forum_topic_closed forum_topic_reopened
	general_forum_topic_hidden general_forum_topic_unhidden pinned_message new_chat_members
	new_chat_member new_chat_participant left_chat_member left_chat_participant new_chat_title
	new_chat_photo delete_chat_photo group_chat_created supergroup_chat_created channel_chat_created
	message_auto_delete_timer_changed migrate_to_chat_id migrate_from_chat_id invoice
	successful_payment refunded_payment users_shared user_shared chat_shared connected_website
	write_access_allowed passport_data proximity_alert_triggered boost_added chat_background_set
	checklist_tasks_done checklist_tasks_added direct_message_price_changed
	paid_message_price_changed chat_owner_left chat_owner_changed video_chat_scheduled
	video_chat_started video_chat_ended video_chat_participants_invited giveaway_created
	giveaway_completed web_app_data suggested_post_approved suggested_post_approval_failed
	suggested_post_declined suggested_post_paid suggested_post_refunded gift unique_gift
	gift_upgrade_sent`)

func fieldSet(list string) map[string]bool {
	set := map[string]bool{}
	for _, f := range strings.Fields(list) {
		set[f] = true
	}
	return set
}

var fieldNameRE = regexp.MustCompile(`^\w+$`)

func asObject(v any) rawObject {
	o, _ := v.(rawObject)
	return o
}

func asString(v any) string {
	s, _ := v.(string)
	return s
}

func asNumber(v any) (float64, bool) {
	n, ok := v.(float64)
	return n, ok
}

func numberText(n float64) string { return strconv.FormatFloat(n, 'f', -1, 64) }

func bytesText(n float64) string {
	if n >= 1024*1024 {
		return fmt.Sprintf("%.1f MB", n/1024/1024)
	}
	return fmt.Sprintf("%.0f KB", math.Max(1, math.Round(n/1024)))
}

// fileKey identifies a file's content: Telegram's unique id, which stays the
// same across updates, else its file id.
func fileKey(media rawObject) string {
	if key := asString(media["file_unique_id"]); key != "" {
		return key
	}
	return asString(media["file_id"])
}

// ownerFile is a file to download. Name is the sender's file name, else a
// name by kind.
type ownerFile struct {
	id   string
	name string
	size int64
}

func fileOf(media rawObject, fallback string) *ownerFile {
	id := asString(media["file_id"])
	if id == "" {
		return nil
	}
	size, _ := asNumber(media["file_size"])
	return &ownerFile{id: id, name: sanitizeFileName(asString(media["file_name"]), fallback), size: int64(size)}
}

// photoDescription names the largest size the bot may download, else the
// largest, with that size's fileKey; "" when there is no usable size. The
// download itself is chosen by downloadAttachment.
func photoDescription(v any) (string, string) {
	sizes, _ := v.([]any)
	var best, bestFitting, bestKey, bestFittingKey string
	var bestArea, bestFittingArea float64
	for _, s := range sizes {
		p := asObject(s)
		w, _ := asNumber(p["width"])
		h, _ := asNumber(p["height"])
		if asString(p["file_id"]) == "" || w <= 0 || h <= 0 {
			continue
		}
		what := fmt.Sprintf("a photo (%sx%s)", numberText(w), numberText(h))
		if w*h > bestArea {
			best, bestKey, bestArea = what, fileKey(p), w*h
		}
		if size, _ := asNumber(p["file_size"]); size <= maxAttachmentBytes && w*h > bestFittingArea {
			bestFitting, bestFittingKey, bestFittingArea = what, fileKey(p), w*h
		}
	}
	if bestFitting != "" {
		return bestFitting, bestFittingKey
	}
	return best, bestKey
}

// mediaKinds is ordered: an animation also has "document".
var mediaKinds = []struct{ field, label, fallback string }{
	{"animation", "a GIF", "animation.mp4"},
	{"document", "a file", "document"},
	{"video", "a video", "video.mp4"},
	{"video_note", "a round video", "video_note.mp4"},
	{"voice", "a voice message", "voice.ogg"},
	{"audio", "an audio file", "audio.mp3"},
	{"sticker", "a sticker", "sticker.webp"},
}

func fact(label string, v any) []string {
	switch value := v.(type) {
	case string:
		if value != "" {
			return []string{label + ": " + value}
		}
	case float64:
		return []string{label + ": " + numberText(value)}
	}
	return nil
}

func position(v any) []string {
	location := asObject(v)
	lat, latOK := asNumber(location["latitude"])
	long, longOK := asNumber(location["longitude"])
	if !latOK || !longOK {
		return nil
	}
	return []string{"position: " + numberText(lat) + ", " + numberText(long)}
}

type messageContent struct {
	what    string
	fileKey string
	facts   []string
	file    *ownerFile
}

// contentOf is the content other than text; nil when the message has none that
// is known. A venue also has "location", so it comes first.
func contentOf(msg rawObject) *messageContent {
	if what, key := photoDescription(msg["photo"]); what != "" {
		return &messageContent{what: what, fileKey: key}
	}

	for _, kind := range mediaKinds {
		if msg[kind.field] == nil {
			continue
		}
		media := asObject(msg[kind.field])
		var details []string
		if duration, ok := asNumber(media["duration"]); ok {
			details = append(details, numberText(duration)+" s")
		}
		if size, ok := asNumber(media["file_size"]); ok && asString(media["file_id"]) != "" {
			details = append(details, bytesText(size))
		}
		what := kind.label
		if len(details) > 0 {
			what += " (" + strings.Join(details, ", ") + ")"
		}
		return &messageContent{
			what:    what,
			fileKey: fileKey(media),
			facts: slices.Concat(
				fact("file name", media["file_name"]),
				fact("type", media["mime_type"]),
				fact("title", media["title"]),
				fact("performer", media["performer"]),
				fact("emoji", media["emoji"]),
			),
			file: fileOf(media, kind.fallback),
		}
	}

	switch {
	case msg["venue"] != nil:
		venue := asObject(msg["venue"])
		return &messageContent{what: "a place", facts: slices.Concat(
			fact("name", venue["title"]), fact("address", venue["address"]), position(venue["location"]))}
	case msg["location"] != nil:
		return &messageContent{what: "a location", facts: position(msg["location"])}
	case msg["contact"] != nil:
		contact := asObject(msg["contact"])
		return &messageContent{what: "a contact", facts: slices.Concat(
			fact("first name", contact["first_name"]), fact("last name", contact["last_name"]),
			fact("phone", contact["phone_number"]))}
	case msg["poll"] != nil:
		poll := asObject(msg["poll"])
		facts := fact("question", poll["question"])
		options, _ := poll["options"].([]any)
		for _, o := range options {
			facts = append(facts, fact("option", asObject(o)["text"])...)
		}
		return &messageContent{what: "a poll", facts: facts}
	case msg["dice"] != nil:
		dice := asObject(msg["dice"])
		return &messageContent{what: "a dice roll", facts: slices.Concat(
			fact("emoji", dice["emoji"]), fact("value", dice["value"]))}
	}
	return nil
}

// hiddenLinks is the URLs hidden behind linked words.
func hiddenLinks(msg rawObject) []string {
	var links []string
	for _, field := range []string{"entities", "caption_entities"} {
		entities, _ := msg[field].([]any)
		for _, e := range entities {
			if entity := asObject(e); entity["type"] == "text_link" {
				links = append(links, fact("link", entity["url"])...)
			}
		}
	}
	return links
}

// replyExcerpt is nil when the message replies to nothing: Telegram points a
// plain topic message at the topic's first one.
func replyExcerpt(msg rawObject) *string {
	hasReply := msg["reply_to_message"] != nil
	reply := asObject(msg["reply_to_message"])
	if hasReply && reply["message_id"] == msg["message_thread_id"] {
		return nil
	}
	quote := asString(asObject(msg["quote"])["text"])
	if !hasReply && quote == "" {
		return nil
	}
	text := quote
	for _, fallback := range []string{asString(reply["text"]), asString(reply["caption"]), "(a message with no text)"} {
		if text == "" {
			text = fallback
		}
	}
	if runes := []rune(text); len(runes) > replyExcerptMax {
		text = string(runes[:replyExcerptMax])
	}
	return &text
}

// describeMessage is the message's parts, or nil when there is nothing to
// deliver (a service message). A forward or a via-bot message has no words of
// the sender's own: all its text is other content. The caller fills in the
// ids.
func describeMessage(raw json.RawMessage, edited bool) (*ownermsg.Message, *ownerFile) {
	var msg rawObject
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, nil
	}

	content := contentOf(msg)
	written := asString(msg["text"])
	if written == "" {
		written = asString(msg["caption"])
	}

	var what string
	var facts []string
	var file *ownerFile
	var key string
	if content != nil {
		what, facts, file, key = content.what, content.facts, content.file, content.fileKey
	} else if written == "" {
		var fields []string
		for field := range msg {
			if serviceFields[field] {
				return nil, nil
			}
			if !envelopeFields[field] {
				fields = append(fields, field)
			}
		}
		if len(fields) == 0 {
			return nil, nil
		}
		slices.Sort(fields)
		fields = slices.DeleteFunc(fields, func(f string) bool { return !fieldNameRE.MatchString(f) })
		what = "a kind of message the relay cannot read (" + strings.Join(fields, ", ") + ")"
	}
	if what != "" && msg["media_group_id"] != nil {
		what += ", one of several sent together"
	}
	if edited {
		what = "an edit of an earlier message; this is the whole new version"
	}

	forwarded := msg["forward_origin"] != nil || msg["via_bot"] != nil
	out := &ownermsg.Message{
		What:      what,
		Forwarded: forwarded,
		Edited:    edited,
		ReplyTo:   replyExcerpt(msg),
		FileKey:   key,
	}
	if forwarded && written != "" {
		out.Other = append(out.Other, written)
	} else {
		out.Text = written
	}
	out.Other = append(out.Other, facts...)
	out.Other = append(out.Other, hiddenLinks(msg)...)

	sentAt := time.Now().UTC()
	if date, ok := asNumber(msg["date"]); ok {
		sentAt = time.Unix(int64(date), 0).UTC()
	}
	out.SentAt, out.VersionAt = sentAt, sentAt
	if date, ok := asNumber(msg["edit_date"]); ok && edited {
		out.VersionAt = time.Unix(int64(date), 0).UTC()
	}
	return out, file
}

package main

import (
	"fmt"
	"strings"
)

const (
	leftOutAttachmentText = "[An earlier image or file was left out of this request: it was over Factory's request size limit.]"
	tooLargeHint          = "This is a request-body byte limit, not the model's context: compact the conversation or start a new session with a short summary; fewer images or smaller tool results also help."
)

type attachmentRef struct {
	list     []any
	index    int
	msgIndex int
}

// trimAttachmentsForBudget proactively trims older image/document attachments
// from an Anthropic Messages body when its compact UTF-8 JSON size exceeds
// maxBytes. All attachments in the most recent message that contains any
// attachment are preserved so multi-image comparison turns stay intact.
func trimAttachmentsForBudget(flavor string, raw []byte, maxBytes int) ([]byte, int) {
	if flavor != "anthropic" || maxBytes <= 0 || len(raw) <= maxBytes {
		return raw, 0
	}
	value, err := decodeJSON(raw)
	if err != nil {
		return raw, 0
	}
	request := objectOf(value)
	if request == nil {
		return raw, 0
	}
	msgs := arrayOf(request["messages"])
	if len(msgs) == 0 {
		return raw, 0
	}

	refs := collectAttachments("anthropic", msgs)
	if len(refs) == 0 {
		return raw, 0
	}
	protectedMsgIdx := refs[len(refs)-1].msgIndex

	trimmed := 0
	remaining := len(raw)
	for _, ref := range refs {
		if ref.msgIndex >= protectedMsgIdx || remaining <= maxBytes {
			break
		}
		original := ref.list[ref.index]
		before, err := encodeJSON(original)
		if err != nil {
			return raw, 0
		}
		replaceAttachment("anthropic", ref)
		after, err := encodeJSON(ref.list[ref.index])
		if err != nil || len(after) >= len(before) {
			ref.list[ref.index] = original
			continue
		}
		remaining -= len(before) - len(after)
		trimmed++
	}
	if trimmed == 0 {
		return raw, 0
	}
	out, err := encodeJSON(request)
	if err != nil {
		return raw, 0
	}
	return out, trimmed
}

// trimAttachmentsForRetry reactively trims older image/file attachments across
// any Factory wire flavor after receiving HTTP 413, keeping only the single
// newest attachment in the conversation.
func trimAttachmentsForRetry(flavor string, raw []byte) ([]byte, int) {
	listKey := attachmentListKey(flavor)
	if listKey == "" {
		return raw, 0
	}
	value, err := decodeJSON(raw)
	if err != nil {
		return raw, 0
	}
	request := objectOf(value)
	if request == nil {
		return raw, 0
	}
	list := arrayOf(request[listKey])
	if len(list) == 0 {
		return raw, 0
	}

	refs := collectAttachments(flavor, list)
	if len(refs) <= 1 {
		return raw, 0
	}

	toTrim := refs[:len(refs)-1]
	for _, ref := range toTrim {
		replaceAttachment(flavor, ref)
	}
	if flavor == "gemini" {
		pruneGeminiFunctionResponsePlaceholders(request)
	}

	encoded, errEnc := encodeJSON(request)
	if errEnc != nil || len(encoded) >= len(raw) {
		return raw, 0
	}
	return encoded, len(toTrim)
}

func attachmentListKey(flavor string) string {
	switch flavor {
	case "anthropic", "chat":
		return "messages"
	case "responses":
		return "input"
	case "gemini":
		return "contents"
	default:
		return ""
	}
}

func isAttachmentPart(flavor string, obj map[string]any) bool {
	if obj == nil {
		return false
	}
	switch flavor {
	case "anthropic":
		typ, _ := stringAt(obj, "type")
		return typ == "image" || typ == "document"
	case "responses":
		typ, _ := stringAt(obj, "type")
		return typ == "input_image" || typ == "input_file"
	case "chat":
		typ, _ := stringAt(obj, "type")
		return typ == "image_url" || typ == "file"
	case "gemini":
		return obj["inlineData"] != nil || obj["inline_data"] != nil || obj["fileData"] != nil || obj["file_data"] != nil
	default:
		return false
	}
}

func collectAttachments(flavor string, rootList []any) []attachmentRef {
	var refs []attachmentRef
	for msgIdx, item := range rootList {
		// Only protocol content arrays contain attachments. Arbitrary tool arguments
		// and result objects may themselves describe an image or file as user data.
		collect := func(parts []any) {
			for i, part := range parts {
				if isAttachmentPart(flavor, objectOf(part)) {
					refs = append(refs, attachmentRef{list: parts, index: i, msgIndex: msgIdx})
				}
			}
		}
		msg := objectOf(item)
		parts := arrayOf(msg["content"])
		if flavor == "gemini" {
			parts = arrayOf(msg["parts"])
		}
		for i, elem := range parts {
			part := objectOf(elem)
			if isAttachmentPart(flavor, part) {
				refs = append(refs, attachmentRef{list: parts, index: i, msgIndex: msgIdx})
			} else if typ, _ := stringAt(part, "type"); flavor == "anthropic" && typ == "tool_result" {
				collect(arrayOf(part["content"]))
			} else if flavor == "gemini" {
				collect(arrayOf(objectOf(part["functionResponse"])["parts"]))
			}
		}
	}
	return refs
}

func replaceAttachment(flavor string, ref attachmentRef) {
	orig := objectOf(ref.list[ref.index])
	switch flavor {
	case "anthropic":
		block := map[string]any{
			"type": "text",
			"text": leftOutAttachmentText,
		}
		if orig != nil {
			if cc, has := orig["cache_control"]; has && cc != nil {
				block["cache_control"] = cc
			}
		}
		ref.list[ref.index] = block
	case "responses":
		ref.list[ref.index] = map[string]any{
			"type": "input_text",
			"text": leftOutAttachmentText,
		}
	case "chat":
		ref.list[ref.index] = map[string]any{
			"type": "text",
			"text": leftOutAttachmentText,
		}
	case "gemini":
		ref.list[ref.index] = map[string]any{
			"text": leftOutAttachmentText,
		}
	}
}

// pruneGeminiFunctionResponsePlaceholders removes placeholder text entries
// inside Gemini functionResponse.parts (which only accept inlineData parts).
func pruneGeminiFunctionResponsePlaceholders(root map[string]any) {
	for _, content := range arrayOf(root["contents"]) {
		cObj := objectOf(content)
		if cObj == nil {
			continue
		}
		for _, part := range arrayOf(cObj["parts"]) {
			pObj := objectOf(part)
			if pObj == nil {
				continue
			}
			fr := objectOf(pObj["functionResponse"])
			if fr == nil {
				continue
			}
			frParts := arrayOf(fr["parts"])
			if len(frParts) == 0 {
				continue
			}
			kept := make([]any, 0, len(frParts))
			for _, fp := range frParts {
				fpObj := objectOf(fp)
				if fpObj != nil {
					if txt, ok := stringAt(fpObj, "text"); ok && txt == leftOutAttachmentText {
						continue
					}
				}
				kept = append(kept, fp)
			}
			fr["parts"] = kept
		}
	}
}

func formatTooLargeMessage(body []byte, trimmed int) string {
	detail := strings.TrimSpace(truncateText(string(body), 300))
	if detail == "" {
		detail = "413 Payload Too Large"
	}
	tried := ""
	if trimmed > 0 {
		noun := "images or files"
		if trimmed == 1 {
			noun = "image or file"
		}
		tried = fmt.Sprintf(" Still exceeded the limit after leaving out %d older %s.", trimmed, noun)
	}
	return fmt.Sprintf("factory upstream HTTP 413 (%s): Factory enforces a request-body byte limit.%s %s", detail, tried, tooLargeHint)
}

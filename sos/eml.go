package sos

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
)

var emlHTMLTagRe = mustCompileLazy(`(?s)<[^>]+>`)

// decodeEML parses a standard RFC 5322 / MIME .eml email file using pure Go
// stdlib into a structured record:
//
//	{from, to, cc, subject, date, body, attachments}
func decodeEML(data []byte) (map[string]any, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("invalid eml: %w", err)
	}

	dec := new(mime.WordDecoder)
	decodeHeader := func(v string) string {
		v = strings.TrimSpace(v)
		if v == "" {
			return ""
		}
		if d, err := dec.DecodeHeader(v); err == nil {
			return strings.TrimSpace(d)
		}
		return v
	}

	from := decodeHeader(msg.Header.Get("From"))
	to := decodeHeader(msg.Header.Get("To"))
	cc := decodeHeader(msg.Header.Get("Cc"))
	subject := decodeHeader(msg.Header.Get("Subject"))
	dateStr := strings.TrimSpace(msg.Header.Get("Date"))
	if t, err := msg.Header.Date(); err == nil {
		dateStr = t.UTC().Format("2006-01-02T15:04:05Z")
	}

	var plainParts []string
	var htmlParts []string
	var attachments []any

	ctHeader := msg.Header.Get("Content-Type")
	cteHeader := msg.Header.Get("Content-Transfer-Encoding")
	if err := extractEMLParts(ctHeader, cteHeader, msg.Body, &plainParts, &htmlParts, &attachments); err != nil {
		return nil, err
	}

	body := strings.TrimSpace(strings.Join(plainParts, "\n\n"))
	if body == "" && len(htmlParts) > 0 {
		stripped := emlHTMLTagRe.ReplaceAllString(strings.Join(htmlParts, "\n"), " ")
		body = strings.TrimSpace(strings.Join(strings.Fields(stripped), " "))
	}

	if attachments == nil {
		attachments = []any{}
	}

	return map[string]any{
		"from":        from,
		"sender":      from,
		"to":          to,
		"cc":          cc,
		"subject":     subject,
		"date":        dateStr,
		"body":        body,
		"attachments": attachments,
	}, nil
}

func extractEMLParts(contentType, transferEncoding string, r io.Reader, plainParts, htmlParts *[]string, attachments *[]any) error {
	mediaType := "text/plain"
	params := map[string]string{}
	if strings.TrimSpace(contentType) != "" {
		if mt, p, err := mime.ParseMediaType(contentType); err == nil {
			mediaType = strings.ToLower(mt)
			params = p
		}
	}

	if strings.HasPrefix(mediaType, "multipart/") {
		boundary := params["boundary"]
		if boundary == "" {
			return nil
		}
		mr := multipart.NewReader(r, boundary)
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return fmt.Errorf("read eml multipart: %w", err)
			}
			disp := strings.ToLower(part.Header.Get("Content-Disposition"))
			filename := part.FileName()
			if strings.Contains(disp, "attachment") || filename != "" {
				raw, _ := io.ReadAll(io.LimitReader(decodeTransferReader(part.Header.Get("Content-Transfer-Encoding"), part), 16<<20))
				*attachments = append(*attachments, map[string]any{
					"filename":     filename,
					"content_type": part.Header.Get("Content-Type"),
					"size":         float64(len(raw)),
				})
				_ = part.Close()
				continue
			}
			err = extractEMLParts(part.Header.Get("Content-Type"), part.Header.Get("Content-Transfer-Encoding"), part, plainParts, htmlParts, attachments)
			_ = part.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}

	raw, err := io.ReadAll(io.LimitReader(decodeTransferReader(transferEncoding, r), 16<<20))
	if err != nil {
		return err
	}
	text := strings.TrimSpace(string(raw))
	if text == "" {
		return nil
	}
	if mediaType == "text/html" {
		*htmlParts = append(*htmlParts, text)
	} else {
		*plainParts = append(*plainParts, text)
	}
	return nil
}

func decodeTransferReader(encoding string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(encoding)) {
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, r)
	default:
		return r
	}
}

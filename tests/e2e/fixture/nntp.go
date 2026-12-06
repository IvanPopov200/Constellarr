package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"log"
	"net"
	"strings"
	"time"

	"github.com/mnightingale/rapidyenc"
)

type nntpServer struct {
	articles map[string][]byte
}

func (s *nntpServer) serve(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	send := func(format string, args ...any) {
		_, _ = fmt.Fprintf(writer, format, args...)
		_ = writer.Flush()
	}
	send("200 constellarr proof NNTP ready\r\n")
	authed := false
	userSeen := false
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(cmd)
		switch {
		case strings.HasPrefix(upper, "AUTHINFO USER"):
			userSeen = strings.TrimSpace(cmd[len("AUTHINFO USER"):]) == "proof"
			if userSeen {
				send("381 password required\r\n")
			} else {
				send("481 authentication rejected\r\n")
			}
		case strings.HasPrefix(upper, "AUTHINFO PASS"):
			if userSeen && strings.TrimSpace(cmd[len("AUTHINFO PASS"):]) == "proof" {
				authed = true
				send("281 authentication accepted\r\n")
			} else {
				send("481 authentication rejected\r\n")
			}
		case !authed:
			send("480 authentication required\r\n")
		case upper == "DATE":
			send("111 %s\r\n", time.Now().UTC().Format("20060102150405"))
		case strings.HasPrefix(upper, "STAT "):
			id := messageID(cmd)
			_, ok := s.articles[id]
			if ok {
				send("223 0 <%s>\r\n", id)
			} else {
				send("430 no such article\r\n")
			}
		case strings.HasPrefix(upper, "BODY "):
			id := messageID(cmd)
			payload, ok := s.articles[id]
			if !ok {
				send("430 no such article\r\n")
				continue
			}
			send("222 0 <%s>\r\n", id)
			writeDotStuffed(writer, payload)
			send(".\r\n")
		case upper == "QUIT":
			send("221 bye\r\n")
			return
		default:
			send("500 command not recognized\r\n")
		}
	}
}

func messageID(cmd string) string {
	fields := strings.Fields(cmd)
	if len(fields) < 2 {
		return ""
	}
	return strings.Trim(fields[1], "<>")
}

// writeDotStuffed sends CRLF lines, doubling a leading dot per RFC 3977.
func writeDotStuffed(w io.Writer, body []byte) {
	for len(body) > 0 {
		line := body
		if i := bytes.Index(body, []byte("\n")); i >= 0 {
			line, body = body[:i], body[i+1:]
		} else {
			body = nil
		}
		line = bytes.TrimSuffix(line, []byte("\r"))
		if len(line) > 0 && line[0] == '.' {
			_, _ = w.Write([]byte{'.'})
		}
		_, _ = w.Write(line)
		_, _ = w.Write([]byte("\r\n"))
	}
}

// encodeArticle yEnc-encodes one whole file with CRLF lines, matching what real posters send.
func encodeArticle(name string, payload []byte) []byte {
	var body bytes.Buffer
	enc, err := rapidyenc.NewEncoder(&body, rapidyenc.Meta{
		FileName: name, FileSize: int64(len(payload)), PartNumber: 1, TotalParts: 1,
		Offset: 0, PartSize: int64(len(payload)),
	})
	if err != nil {
		log.Fatalf("yEnc encoder: %v", err)
	}
	if _, err := enc.Write(payload); err != nil {
		log.Fatalf("yEnc write: %v", err)
	}
	if err := enc.Close(); err != nil {
		log.Fatalf("yEnc close: %v", err)
	}
	text := strings.ReplaceAll(body.String(), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\n", "\r\n")
	header := fmt.Sprintf("Path: %s\r\nSubject: [1/1] \"%s\" yEnc (1/1)\r\nMessage-ID: <article@proof>\r\n\r\n", name, name)
	return []byte(header + text)
}

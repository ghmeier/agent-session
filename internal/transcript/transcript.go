package transcript

import (
	"bufio"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ghmeier/agent-session/internal/protocol"
)

const longestFirstRead = 2 << 20

type Reader struct {
	mutex       sync.Mutex
	transcripts map[string]*transcript
}

type transcript struct {
	read       int64
	content    content
	insideLine bool
}

type content struct {
	lastReply *protocol.Reply
	limit     *protocol.UsageLimit
	worksOn   protocol.Mentions
	rates     []*codexRate
}

var recorders = map[string]func(line []byte, content *content){"claude": recordClaude, "codex": recordCodex, "pi": recordPi}

func (reader *Reader) Describe(sessions []protocol.Session, now time.Time) {
	reader.mutex.Lock()
	defer reader.mutex.Unlock()
	open := map[string]*transcript{}
	for index := range sessions {
		session := &sessions[index]
		record := recorders[session.Agent]
		if session.DeviceID != "" || session.TranscriptFile == "" || record == nil {
			continue
		}
		known := reader.transcripts[session.TranscriptFile]
		if known == nil {
			known = &transcript{}
		}
		if err := known.readNew(session.TranscriptFile, record); err != nil {
			continue
		}
		open[session.TranscriptFile] = known
		known.content.describe(session, now)
	}
	reader.transcripts = open
}

func (content content) describe(session *protocol.Session, now time.Time) {
	if reply := content.lastReply; reply != nil && (session.LastReply == nil || reply.At.After(session.LastReply.At)) {
		session.LastReply = reply
	}
	if limit := content.limit; limit != nil && (limit.ResetsAt.IsZero() || now.Before(limit.ResetsAt)) {
		session.UsageLimit = limit
	}
	session.WorksOn = content.worksOn.PullRequests
}

func (transcript *transcript) readNew(path string, record func(line []byte, content *content)) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if info.Size() < transcript.read {
		transcript.read, transcript.content, transcript.insideLine = 0, content{}, false
	}
	if transcript.read == 0 && info.Size() > longestFirstRead {
		transcript.read, transcript.insideLine = info.Size()-longestFirstRead, true
	}
	if _, err := file.Seek(transcript.read, io.SeekStart); err != nil {
		return err
	}
	for lines := bufio.NewReader(file); ; {
		line, err := lines.ReadBytes('\n')
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		transcript.read += int64(len(line))
		if !transcript.insideLine {
			record(line, &transcript.content)
		}
		transcript.insideLine = false
	}
}

func (content *content) reply(text string, at time.Time) {
	if strings.TrimSpace(text) != "" && !at.IsZero() {
		content.lastReply = &protocol.Reply{Text: text, At: at}
	}
}

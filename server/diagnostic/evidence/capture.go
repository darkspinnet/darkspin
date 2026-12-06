package evidence

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"time"
)

const bootLimit = 64 * 1024
const attemptLimit = 128 * 1024
const contextLimit = 24 * 1024
const recordLimit = 16 * 1024
const previousFailureLimit = 128 * 1024
const failureLimit = 8

type failure struct {
	key     string
	firstAt time.Time
	lastAt  time.Time
	count   uint64
	context string
	first   string
	latest  string
}

type capture struct {
	startedAt              time.Time
	boot                   strings.Builder
	attempt                bytes.Buffer
	attemptStartedAt       time.Time
	attemptStatus          string
	context                bytes.Buffer
	failures               []failure
	previousFailures       string
	startupRevision        uint64
	failureRevision        uint64
	flushedStartupRevision uint64
	flushedFailureRevision uint64
}

func (e *capture) observe(message string, at time.Time) {
	header := message
	if index := strings.IndexByte(header, '\n'); index >= 0 {
		header = header[:index]
	}
	header = clipRecordTo(header, recordLimit)
	record := at.Format(time.RFC3339Nano) + " " + clipRecord(message)
	if !strings.HasSuffix(record, "\n") {
		record += "\n"
	}
	if at.Sub(e.startedAt) <= 2*time.Minute && e.boot.Len() < bootLimit {
		e.boot.WriteString(clipRecordTo(record, bootLimit-e.boot.Len()))
		e.startupRevision++
	}
	isCreate := strings.Contains(header, "game_create ")
	isStart := isCreate || strings.Contains(header, "RakNet campaign player prepare sent") ||
		strings.Contains(header, "RakNet map layout ") || strings.Contains(header, "campaign continue accepted")
	if isStart && (isCreate || e.attemptStatus != "collecting") {
		e.attempt.Reset()
		e.attemptStartedAt = at
		e.attemptStatus = "collecting"
	}
	if e.attemptStatus == "collecting" {
		appendLogTail(&e.attempt, record, attemptLimit)
		e.startupRevision++
		if strings.Contains(header, "RakNet diagnostic mission entry committed") {
			e.attemptStatus = "server publication committed; native rendering is not acknowledged"
		} else if at.Sub(e.attemptStartedAt) > 2*time.Minute {
			e.attemptStatus = "startup observation window ended"
		}
	}
	key := transitionFailure(header)
	if key != "" {
		if len(e.failures) > 0 && e.failures[len(e.failures)-1].key == key {
			current := &e.failures[len(e.failures)-1]
			current.count++
			current.lastAt = at
			current.latest = record
		} else {
			incident := failure{key: strings.Clone(key), firstAt: at, lastAt: at,
				count: 1, context: e.context.String(), first: record, latest: record}
			if len(e.failures) == failureLimit {
				copy(e.failures, e.failures[1:])
				e.failures[len(e.failures)-1] = incident
			} else {
				e.failures = append(e.failures, incident)
			}
		}
		e.failureRevision++
		if e.attemptStatus == "collecting" {
			e.attemptStatus = "failed"
		}
	}
	appendLogTail(&e.context, record, contextLimit)
}

func transitionFailure(header string) string {
	if strings.Contains(header, "Diagnostic startup failed:") {
		return header[strings.Index(header, "Diagnostic startup failed:"):]
	}
	if !strings.Contains(header, " rejected:") && !strings.Contains(header, " failed") {
		return ""
	}
	for _, marker := range []string{"pingZone:", "dungeonPublish:", "pingCampaign", "campaignEntry", "playerPrepare",
		"statusChain", "campaignContinue", "continueRoster:", "rejoin", "hero arrival movement hold failed"} {
		if strings.Contains(header, marker) {
			return header[strings.Index(header, marker):]
		}
	}
	return ""
}

func (e *capture) snapshot() (string, string, uint64, uint64) {
	startup := ""
	if e.startupRevision != e.flushedStartupRevision {
		startup = fmt.Sprintf("Bounded server startup evidence; process=%d started_at=%s\nThis is selected context, not a complete session log.\n\nSERVER INITIALIZATION\n%s\nLATEST MISSION ENTRY started_at=%s status=%s\n%s",
			os.Getpid(), e.startedAt.Format(time.RFC3339Nano), e.boot.String(),
			e.attemptStartedAt.Format(time.RFC3339Nano), e.attemptStatus, e.attempt.String())
	}
	failures := ""
	if e.failureRevision != e.flushedFailureRevision {
		var document strings.Builder
		fmt.Fprintf(&document, "Bounded recent startup/transition failures; process=%d started_at=%s\nPreceding context may include concurrent peers; use each record's IDs and UTC timestamps.\n", os.Getpid(), e.startedAt.Format(time.RFC3339Nano))
		if len(e.failures) == 0 && e.previousFailures == "" {
			document.WriteString("No matching startup or transition failures observed.\n")
		}
		if e.previousFailures != "" {
			document.WriteString("\nPREVIOUS PROCESS EVIDENCE (original timestamps retained)\n")
			document.WriteString(e.previousFailures)
		}
		for _, incident := range e.failures {
			fmt.Fprintf(&document, "\nFAILURE first_at=%s last_at=%s repeats=%d\nPRECEDING CONTEXT\n%sFIRST FAILURE\n%sLATEST FAILURE\n%s",
				incident.firstAt.Format(time.RFC3339Nano), incident.lastAt.Format(time.RFC3339Nano),
				incident.count, incident.context, incident.first, incident.latest)
		}
		failures = document.String()
	}
	return startup, failures, e.startupRevision, e.failureRevision
}

func clipRecord(message string) string { return clipRecordTo(message, recordLimit) }

func clipRecordTo(message string, limit int) string {
	if len(message) <= limit {
		return message
	}
	const notice = "\n[evidence record truncated]\n"
	if limit <= len(notice) {
		return notice[:limit]
	}
	return strings.ToValidUTF8(message[:limit-len(notice)], "?") + notice
}

func appendLogTail(buffer *bytes.Buffer, record string, limit int) {
	buffer.WriteString(record)
	excess := buffer.Len() - limit
	if excess <= 0 {
		return
	}
	removed := buffer.Next(excess)
	if removed[excess-1] != '\n' {
		// Each record ends in a newline. Drop only the incomplete leading line.
		buffer.Next(bytes.IndexByte(buffer.Bytes(), '\n') + 1)
	}
}

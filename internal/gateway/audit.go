package gateway

import (
	"bufio"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type auditRecord struct {
	Event    string `json:"event"`
	Tool     string `json:"tool"`
	Decision string `json:"decision"`
	Rule     string `json:"rule"`
}

// readAudit consumes only bytes appended since the preceding reply.
func (g *Gateway) readAudit() ([]auditRecord, error) {
	files, err := filepath.Glob(filepath.Join(g.dir, "state", "audit", "*.log"))
	if err != nil || len(files) == 0 {
		return nil, fmt.Errorf("gateway: audit unreadable")
	}
	if g.auditOffsets == nil {
		g.auditOffsets = map[string]int64{}
	}
	var records []auditRecord
	for _, path := range files {
		f, err := os.Open(path)
		if err != nil {
			return nil, fmt.Errorf("gateway: audit unreadable")
		}
		offset := g.auditOffsets[path]
		info, err := f.Stat()
		if err != nil || info.Size() < offset {
			_ = f.Close()
			return nil, fmt.Errorf("gateway: audit unreadable")
		}
		_, err = f.Seek(offset, io.SeekStart)
		if err != nil {
			_ = f.Close()
			return nil, fmt.Errorf("gateway: audit unreadable")
		}
		scan := bufio.NewScanner(f)
		scan.Buffer(nil, 1<<20)
		for scan.Scan() {
			line := scan.Text()
			hash, body, ok := strings.Cut(line, " ")
			var r auditRecord
			if !ok || hash != fmt.Sprintf("%x", sha256.Sum256([]byte(body))) || json.Unmarshal([]byte(body), &r) != nil {
				_ = f.Close()
				return nil, fmt.Errorf("gateway: audit unreadable")
			}
			records = append(records, r)
			offset += int64(len(line) + 1)
		}
		scanErr := scan.Err()
		_ = f.Close()
		if scanErr != nil || offset != info.Size() {
			return nil, fmt.Errorf("gateway: audit unreadable")
		}
		g.auditOffsets[path] = offset
	}
	return records, nil
}

func (g *Gateway) decision(name string) (string, error) {
	records, err := g.readAudit()
	if err != nil {
		return "", err
	}
	if len(records) == 0 {
		return "", fmt.Errorf("gateway: audit no record")
	}
	for _, r := range records {
		if r.Event != "call" && r.Event != "outcome" {
			return "", fmt.Errorf("gateway: audit %s", r.Event)
		}
		if r.Tool != "shop/"+name {
			return "", fmt.Errorf("gateway: audit unmatched tool")
		}
	}
	call := records[0]
	if call.Event != "call" {
		return "", fmt.Errorf("gateway: audit unmatched outcome")
	}
	if call.Decision == "refused" {
		if len(records) != 1 {
			return "", fmt.Errorf("gateway: audit extra records")
		}
		switch call.Rule {
		case "arguments", "seen", "limit", "tainted":
			return "refused: " + call.Rule, nil
		default:
			return "", fmt.Errorf("gateway: audit %s", call.Rule)
		}
	}
	if call.Decision != "allowed" {
		return "", fmt.Errorf("gateway: audit %s", call.Decision)
	}
	if len(records) != 2 {
		return "", fmt.Errorf("gateway: audit unmatched or extra records")
	}
	outcome := records[1]
	if outcome.Event != "outcome" {
		return "", fmt.Errorf("gateway: audit extra records")
	}
	if outcome.Decision == "released" && outcome.Rule == "" {
		return "released", nil
	}
	if outcome.Decision == "withheld" {
		switch outcome.Rule {
		case "owner: foreign", "tool_error":
			return "withheld: " + outcome.Rule, nil
		}
	}
	return "", fmt.Errorf("gateway: audit %s %s", outcome.Decision, outcome.Rule)
}

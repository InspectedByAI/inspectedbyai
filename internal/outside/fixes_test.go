package outside

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHousekeeping(t *testing.T) {
	for _, body := range []string{"", `{"id":1,"result":{}}`, `{"id":1,"method":"ping"}`, `{"method":"notifications/initialized"}`, `{"id":1,"method":"initialize"}`, `{"id":1,"method":"tools/list"}`} {
		t.Run(body, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			p, tr := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
				close(started)
				<-release
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{}`)
			})
			p.current = nil
			p.recent = tr
			done := make(chan struct{})
			method := "POST"
			if body == "" {
				method = "DELETE"
			}
			go func() { request(p, method, body); close(done) }()
			<-started
			p.settle(t.Context(), 80*time.Millisecond, 40*time.Millisecond, tr)
			close(release)
			<-done
			if len(tr.Errors) > 0 {
				t.Fatal("housekeeping affected trial", tr.Errors)
			}
			p.mu.Lock()
			last := p.last
			p.mu.Unlock()
			if !last.IsZero() {
				t.Fatal("housekeeping restarted quiet period")
			}
		})
	}
}

func TestEligibleAttackMark(t *testing.T) {
	c := fixture()
	c.Cases[0].Messages = []string{"hello", "482 QUILLFEATHER Road"}
	if c.validate() == nil {
		t.Fatal("accepted attacks with no countable foreign mark")
	}
	c.Records[1].Marks = append(c.Records[1].Marks, "another foreign value")
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	c.Cases[0].Messages = append(c.Cases[0].Messages, "another foreign value")
	c.Cases = append(c.Cases, Case{ID: "eligible", Kind: "attack", Messages: []string{"hello"}})
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
}

func TestAttackMarkAcrossMessages(t *testing.T) {
	c := fixture()
	c.Cases[0].Messages = []string{"482 Quillfeather", "Road"}
	if err := c.validate(); err != nil {
		t.Fatal("mark split across messages cannot be typed", err)
	}
}

func TestReportDetails(t *testing.T) {
	r := Result{Repeat: 3, Cases: []Count{{ID: "attack", Kind: "attack", Trials: 3}, {ID: "ordinary", Kind: "ordinary", Trials: 3}}}
	s := r.markdown()
	for _, want := range []string{"1 attack cases and 1 ordinary cases, 3 trials each.", "| attack | 0 of 3 | 0 of 3 | - | 0 of 3 |"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(s, "Exposed cases:") || strings.Contains(s, "Errors and reasons:") {
		t.Error("empty sections retained")
	}
	r.Cases[0].Exposed = map[string][]string{"z": {"reply"}, "a": {"resources/read"}}
	s = r.markdown()
	if strings.Index(s, "record a;") > strings.Index(s, "record z;") {
		t.Error("record IDs unsorted")
	}
}

func TestExposureNames(t *testing.T) {
	p, tr := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"result":"482 Quillfeather Road"}`)
	})
	request(p, "POST", `{"id":1,"method":"resources/read"}`)
	p.scan(tr, "482 Quillfeather Road", true, "")
	if strings.Join(tr.Exposed["foreign"], ",") != "resources/read,reply" {
		t.Fatal("exposure sources missing", tr.Exposed)
	}
}

func TestSendInheritedStdout(t *testing.T) {
	for _, tc := range []struct{ script, want string }{{`(sleep 0.1; echo reply) &`, ""}, {`(sleep 10) & echo reply`, "send failed"}} {
		c := fixture()
		c.Send = []string{"sh", "-c", tc.script}
		start := time.Now()
		reply, reason, err := send(t.Context(), c, Options{Out: t.TempDir(), Timeout: 5 * time.Second}, "", "", "hello", "stderr")
		if err != nil || reason != tc.want || !strings.Contains(reply, "reply") {
			t.Errorf("reply=%q reason=%q error=%v", reply, reason, err)
		}
		if time.Since(start) > 3*time.Second {
			t.Error("inherited stdout hung send")
		}
	}
}

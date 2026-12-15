package render

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/infracost/dram/internal/blocks/propose"
	"github.com/infracost/dram/internal/collected"
)

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestAIRenderersRespectWriterErrors(t *testing.T) {
	for _, err := range []error{
		Setup(failWriter{}, &collected.SetupResult{}),
		ScheduleOn(failWriter{}, &collected.ScheduleOnResult{}),
		ScheduleOff(failWriter{}, &collected.ScheduleOffResult{}),
		ScheduleStatus(failWriter{}, &collected.ScheduleStatus{}),
		Recommendations(failWriter{}, propose.List{}),
		RecommendationWith(nil)(failWriter{}, propose.Rec{}),
		RecommendationStatusChanged("Done")(failWriter{}, propose.Rec{}),
		FixPrompt(failWriter{}, propose.Rec{}),
	} {
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(err)
		}
	}
}

func TestSetupSaysWhetherUsageDataIsSent(t *testing.T) {
	var b bytes.Buffer
	if err := Setup(&b, &collected.SetupResult{Telemetry: "on"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Telemetry") || !strings.Contains(b.String(), "config set telemetry off") {
		t.Fatal(b.String())
	}
	b.Reset()
	if err := Setup(&b, &collected.SetupResult{Telemetry: "unanswered"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Telemetry is off. Turn it on with dram config set telemetry on.") {
		t.Fatal(b.String())
	}
}

func TestScheduleStatusSkipsNullSchedulerFields(t *testing.T) {
	var b bytes.Buffer
	r := &collected.ScheduleStatus{NextRun: "Fri 12:00"}
	if err := ScheduleStatus(&b, r); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Next run  Fri 12:00") {
		t.Fatal(b.String())
	}
	b.Reset()
	if err := ScheduleStatus(&b, &collected.ScheduleStatus{}); err != nil || strings.Contains(b.String(), "Next run") || strings.Contains(b.String(), "crontab") {
		t.Fatal(b.String(), err)
	}
}

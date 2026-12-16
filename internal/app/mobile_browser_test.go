package app

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/google/uuid"
	"voices/internal/insights"
)

// @feature docs/feature/interface-interactions/ui.md
func TestMobileBrowser(t *testing.T) {
	if os.Getenv("VOICES_BROWSER_TEST") != "1" {
		t.Skip("set VOICES_BROWSER_TEST=1 after building web")
	}
	f, rid, tid, ids := referenceFixture(t)
	f.a.Config.WebDir = "../../web/dist"
	f.a.Config.LLMBaseURL = "http://127.0.0.1:1/v1"
	f.a.Config.LLMModel = "test-model"
	seedFixtureSettings(t, f)
	result := insights.Result{Summary: "手机验收摘要", Chapters: []insights.Chapter{{SegmentID: ids[0], Title: "开场"}, {SegmentID: ids[10], Title: "一个足够长、需要在窄屏下换行显示而不能撑宽页面的章节标题"}}}
	if _, err := f.db.Exec(context.Background(), `INSERT INTO transcription_insights(transcription_id,generation,state,source_hash,result_json,model) VALUES($1,$2,'succeeded','test',$3,'test')`, tid, uuid.NewString(), jsonBytes(result)); err != nil {
		t.Fatal(err)
	}
	_, created := f.json(t, "POST", "/api/v1/transcriptions/"+tid+"/references", map[string]any{"segment_ids": []string{ids[0], ids[1]}}, 201, "")
	code := created["code"].(string)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "vp", "exec", "e2e", "run", "--config", "e2e.mobile.config.ts")
	cmd.Dir = "../../web"
	cmd.Env = append(os.Environ(),
		"E2E_TELEMETRY_DISABLED=1",
		"VOICES_TEST_URL="+f.server.URL,
		"VOICES_MOBILE_RECORDING_PATH=/recordings/"+rid,
		"VOICES_MOBILE_TRANSCRIPT_PATH=/recordings/"+rid+"/transcriptions/"+tid,
		"VOICES_MOBILE_REFERENCE_PATH=/q/"+code,
	)
	output, err := cmd.CombinedOutput()
	t.Log(string(output))
	if err != nil {
		t.Fatal(err)
	}
}

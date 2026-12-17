package ifytvcli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const paidTestTask = "0b7c1a2e-4d5f-4a6b-8c9d-0e1f2a3b4c5d"
const paidTestRequest = "5f0c0a4e-1b2c-4d3e-8f90-123456789abc"

func paidSpec(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// paidTestSite 与 cloudEpisodeTestSite 相同，但签名成片链接 /media/ 不带设备凭据。
func paidTestSite(t *testing.T, handle http.HandlerFunc) string {
	t.Helper()
	testSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v1/auth/device/start":
			jsonReply(w, 200, challengeJSON)
		case r.URL.Path == "/api/v1/auth/device/token":
			deviceReply(w, deviceToken, productionTestScope)
		case strings.HasPrefix(r.URL.Path, "/media/"):
			handle(w, r)
		default:
			if r.Header.Get("Authorization") != "Bearer "+deviceToken {
				t.Error("request did not use the pinned device identity")
			}
			handle(w, r)
		}
	})
	t.Setenv("IFYTV_API_KEY", "")
	authResult(t, authCommand("login"), true, "authorization_required")
	return authResult(t, authCommand("wait"), true, "authenticated")["authorization_id"].(string)
}

func TestDigitalHumanEstimateThenCreateUsesApprovedQuote(t *testing.T) {
	var created atomic.Int32
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/cli/digital-human/estimate":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["script"] != "你好。" || body["avatar_id"] != nil {
				t.Errorf("estimate must send only pricing inputs: %v", body)
			}
			jsonReply(w, 200, `{"segments":1,"total_seconds":5,"hold_seconds":20,"quote":{"quote_id":"q.sig","currency":"USD_1E8","max_units":50000000,"expires_at":"2030-01-01T00:00:00Z"}}`)
		case "POST /api/v1/cli/digital-human/tasks":
			created.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if r.Header.Get("Idempotency-Key") != paidTestRequest || body["quote_id"] != "q.sig" || body["max_units"] != float64(50000000) ||
				body["currency"] != "USD_1E8" || body["avatar_id"] != "a1" || body["api_key"] != nil {
				t.Errorf("create did not carry the approved quote: %v", body)
			}
			jsonReply(w, 202, `{"id":"`+paidTestTask+`","status":"queued"}`)
		case "GET /api/v1/cli/digital-human/tasks/" + paidTestTask:
			jsonReply(w, 200, `{"id":"`+paidTestTask+`","status":"processing","phase":"segmenting","progress":40}`)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	spec := paidSpec(t, `{"avatar_id":"a1","script":"你好。","mode":"standard","ratio":"9:16","duration_seconds":20}`)
	result := invoke(context.Background(), "dh", "estimate", "--spec", spec, "--authorization-id", pin, "--json").result(t, true)
	quote := result["paid_media"].(map[string]any)["quote"].(map[string]any)
	if quote["quote_id"] != "q.sig" {
		t.Fatalf("quote not returned: %v", result)
	}
	invoke(context.Background(), "dh", "create", "--spec", spec, "--authorization-id", pin, "--json").result(t, false)
	if created.Load() != 0 {
		t.Fatal("create must not run without an approved quote")
	}
	result = invoke(context.Background(), "dh", "create", "--spec", spec, "--quote-id", "q.sig", "--currency", "USD_1E8", "--budget-units", "50000000",
		"--request-id", paidTestRequest, "--authorization-id", pin, "--json").result(t, true)
	if result["task_id"] != paidTestTask || created.Load() != 1 {
		t.Fatalf("task not created: %v", result)
	}
	result = invoke(context.Background(), "dh", "status", "--task", paidTestTask, "--authorization-id", pin, "--json").result(t, true)
	if result["status"] != "processing" || result["progress"] != float64(40) {
		t.Fatalf("status not reported: %v", result)
	}
}

func TestPaidEstimateDistinguishesAnInformationalPrice(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/cli/digital-human/estimate" {
			t.Error("the CLI must request the estimate only")
		}
		jsonReply(w, 200, `{"segments":1,"quote":{"executable":false,"unavailable_reason":"budget_unverifiable","currency":"USD_1E8","max_units":50000000}}`)
	})
	spec := paidSpec(t, `{"script":"你好。"}`)
	result := invoke(context.Background(), "dh", "estimate", "--spec", spec, "--authorization-id", pin, "--json").result(t, true)
	quote := result["paid_media"].(map[string]any)["quote"].(map[string]any)
	if result["status"] != "estimate_only" || quote["quote_id"] != nil || quote["executable"] != false {
		t.Fatalf("informational estimate was not reported as estimate-only: %v", result)
	}
}

func TestPaidQuoteAllowsUnpricedInformationalEstimates(t *testing.T) {
	estimateOnly, valid := paidQuoteStatus(json.RawMessage(`{"quote":{"executable":false,"currency":"USD_1E8","unavailable_reason":"budget_unverifiable"}}`))
	if !valid || !estimateOnly {
		t.Fatal("an estimate without a known price must still report that booking is unavailable")
	}
}

func TestPaidMediaReportsMissingMediaApproval(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		jsonReply(w, 403, `{"error":{"code":"media_authorization_required"}}`)
	})
	result := invoke(context.Background(), "dh", "avatars", "--authorization-id", pin, "--json").result(t, false)
	expectError(t, result, "media_authorization_required")
	if !strings.Contains(result["error"].(map[string]any)["message"].(string), "media generation") {
		t.Fatalf("message should explain the missing approval: %v", result)
	}
}

func TestDigitalHumanAttachDownloadsStagesAndAttaches(t *testing.T) {
	var ops []map[string]any
	pin := paidTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/cli/digital-human/tasks/" + paidTestTask:
			jsonReply(w, 200, `{"id":"`+paidTestTask+`","status":"succeeded","video_url":"/media/final.mp4?sig=x"}`)
		case "GET /media/final.mp4":
			if r.Header.Get("Authorization") != "" {
				t.Error("signed result links must be fetched without credentials")
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("Content-Length", strconv.Itoa(len(mp4Fixture)))
			_, _ = w.Write(mp4Fixture)
		case "POST " + productionTestUploads:
			jsonReply(w, 200, fmt.Sprintf(`{"url":%q,"media_type":"video"}`, "http://"+r.Host+productionTestUploads+"/"+assetID))
		case "POST /api/v1/cli/projects/" + projectID + "/operations":
			var batch struct {
				Revision   uint64           `json:"expected_revision"`
				Operations []map[string]any `json:"operations"`
			}
			_ = json.NewDecoder(r.Body).Decode(&batch)
			ops = batch.Operations
			if batch.Revision != 9 || r.Header.Get("Idempotency-Key") != paidTestRequest {
				t.Errorf("wrong revision or key: %d", batch.Revision)
			}
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":10,"results":[{"op_id":"create","affected_ids":["n"]},{"op_id":"attach","affected_ids":["n"]}]}`, projectID, paidTestRequest))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	result := invoke(context.Background(), "dh", "attach", "--task", paidTestTask, "--project", projectID, "--revision", "9",
		"--request-id", paidTestRequest, "--authorization-id", pin, "--json").result(t, true)
	if len(ops) != 2 || ops[0]["type"] != "node.create" || ops[0]["kind"] != "video" || ops[1]["type"] != "asset.attach" || ops[1]["upload_id"] != assetID {
		t.Fatalf("unexpected operations %v", ops)
	}
	if result["status"] != "succeeded" || !strings.Contains(result["project_url"].(string), "node=paid-0b7c1a2e") {
		t.Fatalf("result did not point at the new card: %v", result)
	}
}

func TestInspirationSwapSendsMultipartWithoutBillingKey(t *testing.T) {
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method+" "+r.URL.Path != "POST /api/v1/cli/inspiration-swap/tasks" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			return
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Fatal(err)
		}
		f, _, err := r.FormFile("product_image")
		data, _ := io.ReadAll(f)
		if err != nil || string(data) != "png" || r.FormValue("api_key") != "" || r.FormValue("quote_id") != "q.sig" ||
			r.FormValue("video_id") != "7" || r.FormValue("max_units") != "123" || r.Header.Get("Idempotency-Key") != paidTestRequest {
			t.Errorf("unexpected swap form %v", r.MultipartForm.Value)
		}
		jsonReply(w, 202, `{"id":"`+paidTestTask+`","status":"queued"}`)
	})
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "p.png"), []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(dir, "swap.json")
	_ = os.WriteFile(spec, []byte(`{"video_id":7,"replace":"product","product_image":"p.png"}`), 0o600)
	result := invoke(context.Background(), "inspiration", "swap", "--spec", spec, "--quote-id", "q.sig", "--currency", "USD_1E8", "--budget-units", "123",
		"--request-id", paidTestRequest, "--authorization-id", pin, "--json").result(t, true)
	if result["task_id"] != paidTestTask {
		t.Fatalf("swap not created: %v", result)
	}
}

func TestInspirationRemixBuildsCardsInBatches(t *testing.T) {
	var mu sync.Mutex
	var uploads atomic.Int32
	var firstFrameLimited bool
	var limitedBatchKey, limitedBatchBody string
	keys := map[string]bool{}
	nodes := map[string]map[string]any{}
	var links, attaches int
	revision := uint64(5)
	pin := cloudEpisodeTestSite(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/cli/inspiration/videos/7":
			var shots []string
			for i := range 12 {
				shots = append(shots, fmt.Sprintf(`{"index":%d,"start":%d,"end":%d,"prompt":"镜头%d","line":"台词%d","keyframe_url":"/api/v1/cli/inspiration/media/inspiration/1001/shot-%02d.jpg"}`, i, i*3, i*3+3, i, i, i))
			}
			jsonReply(w, 200, `{"video":{"id":7,"title":"t","width":720,"height":1280,"source_url":"https://example.test/v"},"breakdown":{"shots":[`+strings.Join(shots, ",")+`],"summary":{"slots":[{"name":"主角","original":"女生"}]}}}`)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, "/api/v1/cli/inspiration/media/"):
			if !firstFrameLimited {
				firstFrameLimited = true
				jsonReply(w, http.StatusTooManyRequests, `{"error":{"code":"rate_limit_exceeded"}}`)
				return
			}
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("\xff\xd8\xff\xe0jpeg"))
		case r.Method == "POST" && r.URL.Path == productionTestUploads:
			n := uploads.Add(1)
			jsonReply(w, 200, fmt.Sprintf(`{"url":%q,"media_type":"image"}`, "http://"+r.Host+productionTestUploads+"/"+fmt.Sprintf("00000000-0000-4000-8000-%012d", n)))
		case r.Method == "POST" && r.URL.Path == "/api/v1/cli/projects/"+projectID+"/operations":
			key := r.Header.Get("Idempotency-Key")
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read batch: %v", err)
			}
			if len(keys) == 1 {
				if limitedBatchKey == "" {
					limitedBatchKey, limitedBatchBody = key, string(body)
					jsonReply(w, http.StatusTooManyRequests, `{"error":{"code":"rate_limit_exceeded"}}`)
					return
				}
				if key != limitedBatchKey || string(body) != limitedBatchBody {
					t.Error("retry changed the request key or body of the existing batch")
				}
			}
			if !validUUID(key) || keys[key] {
				t.Errorf("each batch needs its own request key: %q", key)
			}
			keys[key] = true
			var batch struct {
				Revision   uint64           `json:"expected_revision"`
				Operations []map[string]any `json:"operations"`
			}
			_ = json.Unmarshal(body, &batch)
			if batch.Revision != revision || len(batch.Operations) > 64 {
				t.Errorf("batch revision %d (want %d), %d ops", batch.Revision, revision, len(batch.Operations))
			}
			var results []string
			for _, op := range batch.Operations {
				switch op["type"] {
				case "node.create":
					nodes[op["node_id"].(string)] = op
				case "connection.create":
					if nodes[op["source_node_id"].(string)] == nil || nodes[op["target_node_id"].(string)] == nil {
						t.Errorf("link before its cards: %v", op)
					}
					links++
				case "asset.attach":
					if nodes[op["node_id"].(string)]["kind"] != "image" {
						t.Errorf("keyframes attach to image cards: %v", op)
					}
					attaches++
				}
				results = append(results, fmt.Sprintf(`{"op_id":%q,"affected_ids":[]}`, op["op_id"]))
			}
			revision++
			jsonReply(w, 200, fmt.Sprintf(`{"project_id":%q,"operation_id":%q,"revision":%d,"results":[%s]}`, projectID, key, revision, strings.Join(results, ",")))
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	result := invoke(ctx, "inspiration", "remix", "--id", "7", "--project", projectID, "--revision", "5",
		"--request-id", paidTestRequest, "--authorization-id", pin, "--json").result(t, true)
	videos := 0
	for _, node := range nodes {
		if node["kind"] == "video" {
			videos++
			settings := node["settings"].(map[string]any)
			if settings["size"] != "9:16" || settings["seconds"].(float64) < 4 || settings["seconds"].(float64) > 15 {
				t.Errorf("video card settings %v", settings)
			}
		}
	}
	// 36 秒按 15 秒上限分 3 段；12 张原画面各挂一次。
	if videos != 3 || attaches != 12 || uploads.Load() != 12 || links != 1+3*2+12 || len(keys) < 3 || !firstFrameLimited || limitedBatchKey == "" {
		t.Fatalf("videos=%d attaches=%d uploads=%d links=%d batches=%d", videos, attaches, uploads.Load(), links, len(keys))
	}
	if result["status"] != "succeeded" {
		t.Fatalf("remix not finished: %v", result)
	}
}

func TestSplitRemixSegmentsKeepsModelLimits(t *testing.T) {
	segments := splitRemixSegments([]remixShot{{Start: 0, End: 2}, {Start: 2, End: 40}, {Start: 40, End: 41}})
	total := 0.0
	for _, seg := range segments {
		span := seg[len(seg)-1].End - seg[0].Start
		if span < remixMinSeconds || span > remixMaxSeconds {
			t.Fatalf("segment of %.1f s outside 4-15 s: %v", span, segments)
		}
		total += span
	}
	if total != 41 {
		t.Fatalf("segments must cover the source: %v", segments)
	}
	if id := derivedRequestID(paidTestRequest, "nodes0"); !validUUID(id) || id == derivedRequestID(paidTestRequest, "nodes64") {
		t.Fatalf("derived request IDs must be distinct UUIDs: %s", id)
	}
}

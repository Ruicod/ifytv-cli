package ifytvcli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const publicCanvasCatalog = `{"channels":[
	{"id":"chat","capability":"text","base_url":"https://internal.test","api_version_path":"/private",
	 "models":[{"model":"site-text","display_name":"Text","params":{"reasoning":["low","high"]},"available":true}]},
	{"id":"image","capability":"image","models":[{"model":"site-image","display_name":"Image","params":{}}]},
	{"id":"video","capability":"video","models":[{"model":"mhseedance-2.0-time","display_name":"Video","params":{"resolutions":["720p"]}}]},
	{"id":"audio","capability":"audio","models":[]}
]}`

func TestCanvasModelsReadsPublicChannelsWithoutCredentials(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v1/canvas/channels" ||
			r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("the model catalog must be an unauthenticated canvas GET")
		}
		jsonReply(w, http.StatusOK, publicCanvasCatalog)
	}))
	defer site.Close()
	t.Setenv("IFYTV_BASE_URL", site.URL)

	blockedState := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blockedState, []byte("not state"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("IFYTV_STATE_DIR", blockedState)

	for _, key := range []string{testKey, ""} {
		t.Setenv("IFYTV_API_KEY", key)
		result := invoke(context.Background(), "canvas", "models", "--json").result(t, true)
		catalog, ok := result["canvas_model_catalog"].(map[string]any)
		if !ok || catalog["source"] != "site_publication" || result["capability_catalog"] != nil || result["authorization_id"] != nil {
			t.Fatalf("unexpected public catalog result: %v", result)
		}
		channels := catalog["channels"].([]any)
		if len(channels) != 4 {
			t.Fatalf("unexpected channel count: %v", channels)
		}
		for index, want := range []string{"text", "image", "video", "audio"} {
			channel := channels[index].(map[string]any)
			models := channel["models"].([]any)
			if channel["capability"] != want || channel["base_url"] != nil || channel["api_version_path"] != nil {
				t.Fatalf("unexpected public channel: %v", channel)
			}
			if want == "audio" {
				if len(models) != 0 {
					t.Fatalf("expected a valid empty audio list: %v", models)
				}
				continue
			}
			if len(models) != 1 {
				t.Fatalf("expected one %s model: %v", want, models)
			}
			model := models[0].(map[string]any)
			if model["available"] != nil {
				t.Fatalf("public model was assigned execution access: %v", model)
			}
			if want == "video" && (model["model"] != "mhseedance-2.0-time" ||
				model["params"].(map[string]any)["resolutions"].([]any)[0] != "720p") {
				t.Fatalf("expected native video model parameters: %v", model)
			}
		}
	}
	plain := invoke(context.Background(), "canvas", "models")
	if plain.code != 0 || !strings.Contains(plain.out, "capabilities search") || !strings.Contains(plain.out, "mhseedance-2.0-time") {
		t.Fatalf("expected publication scope and model in terminal output: %+v", plain)
	}
}

func TestCanvasModelsRejectsCrossOriginRedirect(t *testing.T) {
	var requests atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		jsonReply(w, http.StatusOK, publicCanvasCatalog)
	}))
	defer target.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/api/v1/canvas/channels", http.StatusFound)
	}))
	defer site.Close()
	t.Setenv("IFYTV_BASE_URL", site.URL)
	result := invoke(context.Background(), "canvas", "models", "--json").result(t, false)
	if result["error"].(map[string]any)["code"] != "redirect_rejected" || requests.Load() != 0 {
		t.Fatalf("unexpected redirect result: %v, requests %d", result, requests.Load())
	}
}

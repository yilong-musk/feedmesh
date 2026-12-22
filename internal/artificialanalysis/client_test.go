package artificialanalysis

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAnonymous(t *testing.T) {
	const payload = `{"initialModels":[{"id":"1","modelCreatorName":"Lab","release":{"slug":"one"},"name":"One","intelligenceIndex":42,"isOpenWeights":true,"scores":{"frontiercode-2-0":0.8},"price1mInputTokens":0},{"id":"2","name":"Two","intelligenceIndex":null,"outputSpeed":30}]}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/leaderboards/models" || r.Header.Get("Authorization") != "" || r.Header.Get("X-Api-Key") != "" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected request")
		}
		for _, part := range []string{payload[:13], payload[13:]} {
			b, _ := json.Marshal(part)
			fmt.Fprintf(w, `<script>self.__next_f.push([1,%s])</script>`, b)
		}
	}))
	defer upstream.Close()
	models, err := New(Config{BaseURL: upstream.URL}).Fetch(t.Context(), "language")
	if err != nil || len(models) != 2 || models[0].Metrics["intelligence"] != 42 || models[0].Metrics["frontiercode-2-0"] != 0.8 {
		t.Fatal(models, err)
	}
	if _, ok := models[1].Metrics["intelligence"]; ok {
		t.Fatal("null ranked")
	}
	if _, ok := models[0].Metrics["input-price"]; !ok {
		t.Fatal("lost zero")
	}
}
func TestBadDocument(t *testing.T) {
	for _, status := range []int{200, 403, 429} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(status)
			fmt.Fprint(w, "<html>unavailable</html>")
		}))
		_, err := New(Config{BaseURL: srv.URL}).Fetch(t.Context(), "language")
		srv.Close()
		if err == nil || (status == 429 && !errors.Is(err, ErrRateLimited)) {
			t.Fatal(status, err)
		}
	}
}

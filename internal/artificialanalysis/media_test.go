package artificialanalysis

import (
	"encoding/json"
	"errors"
	"math"
	"testing"
)

func mediaPage(data string) []byte {
	var page []byte
	for _, part := range []string{data[:len(data)/2], data[len(data)/2:]} {
		raw, _ := json.Marshal(part)
		page = append(page, `<script>self.__next_f.push([1,`...)
		page = append(page, raw...)
		page = append(page, `])</script>`...)
	}
	return page
}

func TestMediaArena(t *testing.T) {
	// Reduced Flight records from the public arena pages.
	const rows = `[{"values":{"id":"a","name":"Muse Video 2 (720p)","creator":{"name":"Meta"},"elo":1259.64}},{"values":{"id":"old","name":"Inactive","isCurrent":false,"elo":1000}}]`
	const video = `1:{"withAudioData":"$Q70","withoutAudioData":"$Q407"}
407:[[null,[{"values":{"id":"a","name":"Muse Video 2 (720p)","creator":{"name":"Meta"},"elo":1250.65}}]]]
70:[[null,` + rows + `],["other",[]]]`
	for board, data := range map[string]string{
		"text-to-image": "1:{\"initialData\":\"$Q67\"}\n67:[[null," + rows + "]]",
		"text-to-speech": `1:{"data":"$Q66"}
66:[[null,"$Q67"],["assistants","$Q2eb"]]
67:[[null,` + rows + `]]`,
		"music-instrumental": `1:{"initialData":` + rows + `}`,
		"text-to-video":      video, "text-to-video-audio": video,
	} {
		want := 1259.64
		if board == "text-to-video" {
			want = 1250.65
		}
		got, err := parseMedia(board, mediaPage(data))
		if err != nil || len(got) != 1 || got[0].ID != "a" || got[0].Creator != "Meta" || got[0].Name != "Muse Video 2 (720p)" || got[0].Metrics[board] != want || mediaAscending[board] {
			t.Errorf("%s: %+v, %v", board, got, err)
		}
	}
}

func TestMediaDuplicateIDs(t *testing.T) {
	const arena = `{"values":{"id":"a","name":"A","elo":10}}`
	const speech = `{"modelKey":"a","name":"A","sliceKey":"overall","elo":10}`
	const host = `{"id":"a","name":"A","aaWerIndex":0.1}`
	for board, data := range map[string]string{
		"music-instrumental": `{"initialData":[` + arena + `,` + arena + `]}`,
		"speech-to-speech":   `{"arenaResults":[` + speech + `,` + speech + `]}`,
		"speech-to-text":     `{"defaultSelected":[` + host + `],"hostModels":[` + host + `,"$7d:props:children:props:defaultSelected:0"]}`,
	} {
		if _, err := parseMedia(board, mediaPage(data)); !errors.Is(err, ErrUpstream) {
			t.Errorf("%s: duplicate ID returned %v", board, err)
		}
	}
}

func TestMediaInvalid(t *testing.T) {
	for _, data := range []string{"", `{"initialData":"$Q67"}`, `{"initialData":[]}`, `{"initialData":[{"values":{"id":"a","name":"A","elo":null}}]}`} {
		if _, err := parseMedia("music-instrumental", mediaPage(data)); !errors.Is(err, ErrUpstream) {
			t.Errorf("%s: %v", data, err)
		}
	}
}
func TestMediaSpeechArena(t *testing.T) {
	page := mediaPage(`{"arenaResults":[{"modelKey":"fluid-chatter-medium","name":"Gemini Live Duplex 1 (Medium)","creatorName":"Google","sliceKey":"overall","elo":1105.66},{"sliceKey":"agentic","elo":1222}]}`)
	got, err := parseMedia("speech-to-speech", page)
	if err != nil || len(got) != 1 || got[0].ID != "fluid-chatter-medium" || got[0].Creator != "Google" || got[0].Metrics["speech-to-speech"] != 1105.66 {
		t.Fatalf("%+v, %v", got, err)
	}
}

func TestMediaTranscription(t *testing.T) {
	const selected = `{"defaultSelected":[{"id":"a","name":"Fun-Realtime-ASR-preview","host":{"name":"Alibaba Cloud"},"aaWerIndex":0.016698}],`
	page := mediaPage(selected + `"hostModels":[{"id":"b","name":"B","aaWerIndex":0},"$7d:props:children:props:defaultSelected:0"]}`)
	got, err := parseMedia("speech-to-text", page)
	if err != nil || len(got) != 2 || got[1].ID != "a" || got[1].Creator != "Alibaba Cloud" || math.Abs(got[1].Metrics["speech-to-text"]-1.6698) > 1e-12 || !mediaAscending["speech-to-text"] {
		t.Fatalf("%+v, %v", got, err)
	}
	if _, err := parseMedia("speech-to-text", mediaPage(selected+`"hostModels":["$7d:props:children:props:defaultSelected:5"]}`)); !errors.Is(err, ErrUpstream) {
		t.Fatal(err)
	}
}

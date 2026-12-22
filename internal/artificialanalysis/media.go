package artificialanalysis

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
)

var mediaPaths = map[string]string{
	"speech-to-speech":     "/speech-to-speech",
	"speech-to-text":       "/speech-to-text/non-streaming",
	"text-to-image":        "/image/leaderboard/text-to-image",
	"image-editing":        "/image/leaderboard/editing",
	"text-to-video":        "/video/leaderboard/text-to-video",
	"image-to-video":       "/video/leaderboard/image-to-video",
	"text-to-video-audio":  "/video/leaderboard/text-to-video",
	"image-to-video-audio": "/video/leaderboard/image-to-video",
	"text-to-speech":       "/text-to-speech/leaderboard/provider-voice",
	"music-instrumental":   "/music/leaderboard/instrumental",
	"music-with-vocals":    "/music/leaderboard/vocals",
}
var mediaAscending = map[string]bool{"speech-to-text": true}

func mediaField(data []byte, key string) []byte {
	_, tail, _ := bytes.Cut(data, []byte(`"`+key+`":`))
	return tail
}

// Flight maps use the null key for the overall ranking. Provider voice nests two maps.
func mediaOverall(data, value []byte) []byte {
	for range 2 {
		if !bytes.HasPrefix(value, []byte(`"$Q`)) {
			break
		}
		id, _, ok := bytes.Cut(value[3:], []byte(`"`))
		if !ok || len(id) == 0 || len(id) > 16 {
			return nil
		}
		_, value, _ = bytes.Cut(data, []byte("\n"+string(id)+":[[null,"))
	}
	return value
}

func parseMedia(board string, html []byte) ([]Model, error) {
	if mediaPaths[board] == "" {
		return nil, ErrUpstream
	}
	models, err := mediaModels(board, flight(html))
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(models))
	for _, model := range models {
		if seen[model.ID] {
			return nil, ErrUpstream
		}
		seen[model.ID] = true
	}
	return models, nil
}

func mediaModels(board string, data []byte) ([]Model, error) {
	key := "initialData"
	switch board {
	case "speech-to-speech":
		return speechArena(data)
	case "speech-to-text":
		return transcription(data)
	case "text-to-video", "image-to-video":
		key = "withoutAudioData"
	case "text-to-video-audio", "image-to-video-audio":
		key = "withAudioData"
	case "text-to-speech":
		key = "data"
	}
	var rows []struct {
		Values struct {
			ID, Name  string
			Creator   struct{ Name string }
			Elo       *float64
			IsCurrent *bool
		}
	}
	raw := mediaOverall(data, mediaField(data, key))
	if json.NewDecoder(bytes.NewReader(raw)).Decode(&rows) != nil {
		return nil, ErrUpstream
	}
	var models []Model
	for _, row := range rows {
		v := row.Values
		if v.IsCurrent != nil && !*v.IsCurrent {
			continue
		}
		if v.ID == "" || v.Name == "" || v.Elo == nil {
			return nil, ErrUpstream
		}
		models = append(models, Model{ID: v.ID, Name: v.Name, Creator: v.Creator.Name, Metrics: map[string]float64{board: *v.Elo}})
	}
	if len(models) == 0 {
		return nil, ErrUpstream
	}
	return models, nil
}

func speechArena(data []byte) ([]Model, error) {
	var rows []struct {
		ModelKey, Name, CreatorName, SliceKey string
		Elo                                   *float64
	}
	if json.NewDecoder(bytes.NewReader(mediaField(data, "arenaResults"))).Decode(&rows) != nil {
		return nil, ErrUpstream
	}
	var models []Model
	for _, r := range rows {
		if r.SliceKey != "overall" {
			continue
		}
		if r.ModelKey == "" || r.Name == "" || r.Elo == nil {
			return nil, ErrUpstream
		}
		models = append(models, Model{ID: r.ModelKey, Name: r.Name, Creator: r.CreatorName, Metrics: map[string]float64{"speech-to-speech": *r.Elo}})
	}
	if len(models) == 0 {
		return nil, ErrUpstream
	}
	return models, nil
}

func transcription(data []byte) ([]Model, error) {
	var selected, hosts []json.RawMessage
	if json.NewDecoder(bytes.NewReader(mediaField(data, "defaultSelected"))).Decode(&selected) != nil || json.NewDecoder(bytes.NewReader(mediaField(data, "hostModels"))).Decode(&hosts) != nil || len(hosts) == 0 {
		return nil, ErrUpstream
	}
	var models []Model
	for _, raw := range hosts {
		// The table reuses host models already serialized in the chart selection.
		if raw[0] == '"' {
			var ref string
			if json.Unmarshal(raw, &ref) != nil {
				return nil, ErrUpstream
			}
			_, index, ok := strings.Cut(ref, ":defaultSelected:")
			n, err := strconv.Atoi(index)
			if !ok || err != nil || n < 0 || n >= len(selected) {
				return nil, ErrUpstream
			}
			raw = selected[n]
		}
		var r struct {
			ID, Name string
			Host     struct{ Name string }
			WER      *float64 `json:"aaWerIndex"`
		}
		if json.Unmarshal(raw, &r) != nil || r.ID == "" || r.Name == "" || r.WER == nil {
			return nil, ErrUpstream
		}
		models = append(models, Model{ID: r.ID, Name: r.Name, Creator: r.Host.Name, Metrics: map[string]float64{"speech-to-text": 100 * *r.WER}})
	}
	return models, nil
}

package service

import (
	"bytes"
	"encoding/xml"
	"strings"
	"testing"
)

func TestBuildHNFCPXML19ValidXMLTransitionsAndAudio(t *testing.T) {
	raw := buildHNFCPXML19(hnFCPXMLBuildInput{
		ProjectName:   "海浪短片 & <测试>",
		Width:         1920,
		Height:        1080,
		FPS:           24,
		TotalDuration: 8.5,
		Clips: []hnFCPXMLClipSpec{
			{
				Name:              "Shot 1 · 开场",
				FileName:          "001_res1.mp4",
				FinalAbsPath:      `E:\GPT Work\proj\exports\jianying-drafts\h1\media\001_res1.mp4`,
				SourceDurationSec: 5.0,
				TrimInSec:         0.5,
				EffectiveDurSec:   4.5,
				TimelineStartSec:  0,
				HasAudio:          true,
			},
			{
				Name:              "Shot 2 · 推进",
				FileName:          "002_res2.mp4",
				FinalAbsPath:      `E:\GPT Work\proj\exports\jianying-drafts\h1\media\002_res2.mp4`,
				SourceDurationSec: 5.0,
				TrimInSec:         0,
				EffectiveDurSec:   4.5,
				TimelineStartSec:  4.0,
				HasAudio:          false,
			},
		},
		TransitionType: "dissolve",
		TransitionDur:  0.5,
		AudioTracks: []hnFCPXMLAudioTrackSpec{
			{
				Name:            "海浪配乐",
				FileName:        "bgm_a1.wav",
				FinalAbsPath:    `E:\GPT Work\proj\exports\jianying-drafts\h1\audio\bgm_a1.wav`,
				DurationSec:     12.0,
				TimelineStart:   0,
				ClipDurationSec: 8.5,
				Volume:          0.35,
				Lane:            -1,
				Role:            "music",
			},
			{
				Name:            "旁白",
				FileName:        "vo_a2.wav",
				FinalAbsPath:    `E:\GPT Work\proj\exports\jianying-drafts\h1\audio\vo_a2.wav`,
				DurationSec:     3.0,
				TimelineStart:   5.5,
				ClipDurationSec: 3.0,
				Volume:          1.0,
				Lane:            -2,
				Role:            "dialogue",
			},
		},
	})

	xmlStr := string(raw)
	if !strings.HasPrefix(xmlStr, `<?xml version="1.0" encoding="UTF-8"?>`) {
		t.Fatalf("missing xml header: %s", xmlStr[:80])
	}
	if !strings.Contains(xmlStr, `<!DOCTYPE fcpxml>`) || !strings.Contains(xmlStr, `<fcpxml version="1.9">`) {
		t.Fatalf("missing fcpxml 1.9 root")
	}

	// Verify strict well-formed XML via stdlib decoder.
	dec := xml.NewDecoder(bytes.NewReader(raw))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatalf("invalid XML token: %v\n%s", err, xmlStr)
		}
	}

	// Verify frame-aligned 24fps duration: (4.5 - 0.5) + 0.5 + (4.5 - 0.5) = 8.5s -> 204 frames -> 20400/2400s.
	if !strings.Contains(xmlStr, `frameDuration="100/2400s"`) {
		t.Fatalf("missing 24fps frameDuration: %s", xmlStr)
	}
	if !strings.Contains(xmlStr, `duration="20400/2400s"`) {
		t.Fatalf("expected exact 8.5s sequence duration 20400/2400s, got:\n%s", xmlStr)
	}
	// Verify Windows drive URI preserves E: and escapes spaces.
	if !strings.Contains(xmlStr, `src="file:///E:/GPT%20Work/proj/exports/jianying-drafts/h1/media/001_res1.mp4"`) {
		t.Fatalf("unexpected media-rep URI:\n%s", xmlStr)
	}
	// Verify transition and audio lanes + adjust-volume + dialogue role anchored to Clip 2.
	if !strings.Contains(xmlStr, `<transition name="Cross Dissolve"`) {
		t.Fatalf("missing Cross Dissolve transition:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, `lane="-1"`) || !strings.Contains(xmlStr, `lane="-2"`) || !strings.Contains(xmlStr, `role="dialogue"`) || !strings.Contains(xmlStr, `<adjust-volume amount="-9.12dB"/>`) {
		t.Fatalf("missing expected audio lanes/role/volume:\n%s", xmlStr)
	}
	// Voiceover at 5.5s falls inside Clip 2 (offset=4.5s, clipStart=0.5s), so its parent-relative offset is 0.5 + (5.5 - 4.5) = 1.5s = 3600/2400s.
	if !strings.Contains(xmlStr, `lane="-2" offset="3600/2400s"`) {
		t.Fatalf("expected voiceover anchored inside Clip 2 at offset 3600/2400s, got:\n%s", xmlStr)
	}
	// Verify XML escaping of special chars in project name.
	if !strings.Contains(xmlStr, `name="海浪短片 &amp; &lt;测试&gt;"`) {
		t.Fatalf("project name not properly escaped:\n%s", xmlStr)
	}
}

func TestBuildHNSRTSubtitles(t *testing.T) {
	if got := buildHNSRTSubtitles(nil); got != nil {
		t.Fatalf("expected nil for empty cues, got %q", string(got))
	}
	raw := buildHNSRTSubtitles([]hnSubtitleCue{
		{StartSec: 0, EndSec: 4.25, Text: "海浪拍打着礁石"},
		{StartSec: 4.75, EndSec: 9.5, Text: "远处的灯塔亮起\n\n   \n夜幕降临"},
	})
	srt := string(raw)
	if !strings.Contains(srt, "1\n00:00:00,000 --> 00:00:04,250\n海浪拍打着礁石\n") {
		t.Fatalf("unexpected cue 1: %s", srt)
	}
	if !strings.Contains(srt, "2\n00:00:04,750 --> 00:00:09,500\n远处的灯塔亮起\n夜幕降临\n") {
		t.Fatalf("unexpected cue 2 (blank lines must be stripped): %s", srt)
	}
}

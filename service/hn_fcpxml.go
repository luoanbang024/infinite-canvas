package service

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"net/url"
	"path/filepath"
	"strings"
)

const (
	hnHandoffFCPXMLFile    = "timeline.fcpxml"
	hnHandoffSubtitlesFile = "subtitles.srt"
)

type hnFCPXMLClipSpec struct {
	Name              string
	FileName          string
	FinalAbsPath      string
	SourceDurationSec float64
	TrimInSec         float64
	EffectiveDurSec   float64
	TimelineStartSec  float64
	HasAudio          bool
}

type hnFCPXMLAudioTrackSpec struct {
	Name            string
	FileName        string
	FinalAbsPath    string
	DurationSec     float64
	TimelineStart   float64
	ClipDurationSec float64
	Volume          float64
	Lane            int
	Role            string
}

type hnFCPXMLBuildInput struct {
	ProjectName    string
	Width          int
	Height         int
	FPS            int
	TotalDuration  float64
	Clips          []hnFCPXMLClipSpec
	TransitionType string
	TransitionDur  float64
	AudioTracks    []hnFCPXMLAudioTrackSpec
}

type hnSubtitleCue struct {
	StartSec float64
	EndSec   float64
	Text     string
}

func fcpxmlFormatName(width, height, fps int) string {
	switch {
	case width == 1920 && height == 1080:
		return fmt.Sprintf("FFVideoFormat1080p%d", fps)
	case width == 1080 && height == 1920:
		return fmt.Sprintf("FFVideoFormat1080x1920p%d", fps)
	default:
		return fmt.Sprintf("FFVideoFormat%dx%dp%d", width, height, fps)
	}
}

func fcpxmlFrames(seconds float64, fps int, allowZero bool) int64 {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		if allowZero {
			return 0
		}
		return 1
	}
	frames := int64(math.Round(seconds * float64(fps)))
	if frames <= 0 && !allowZero {
		return 1
	}
	if frames < 0 {
		return 0
	}
	return frames
}

func fcpxmlRational(frames int64, fps int) string {
	if frames <= 0 {
		return "0s"
	}
	return fmt.Sprintf("%d/%ds", frames*100, fps*100)
}

func hnLocalFileURI(absPath string) string {
	slashed := filepath.ToSlash(absPath)
	isUNC := strings.HasPrefix(slashed, "//")
	trimmed := strings.TrimPrefix(slashed, "/")
	if isUNC {
		trimmed = strings.TrimPrefix(slashed, "//")
	}
	parts := strings.Split(trimmed, "/")
	for i, part := range parts {
		if i == 0 && len(part) == 2 && part[1] == ':' && ((part[0] >= 'A' && part[0] <= 'Z') || (part[0] >= 'a' && part[0] <= 'z')) {
			continue
		}
		parts[i] = url.PathEscape(part)
	}
	encoded := strings.Join(parts, "/")
	if isUNC {
		return "file://" + encoded
	}
	return "file:///" + encoded
}

func fcpxmlVolumeDB(volume float64) string {
	if volume <= 0.0001 {
		return "-96dB"
	}
	db := 20 * math.Log10(volume)
	if db < -96 {
		db = -96
	}
	if db > 12 {
		db = 12
	}
	return fmt.Sprintf("%.2fdB", db)
}

func xmlAttrEscape(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// buildHNFCPXML19 renders a DaVinci Resolve Studio / FCPX compatible FCPXML 1.9 document.
// Note: Host file:/// URIs are written strictly into the on-disk .fcpxml file and never returned in JSON APIs.
func buildHNFCPXML19(in hnFCPXMLBuildInput) []byte {
	fps := in.FPS
	if fps != 24 && fps != 30 {
		fps = 24
	}
	frameDur := fmt.Sprintf("100/%ds", fps*100)
	formatName := fcpxmlFormatName(in.Width, in.Height, fps)
	hasTransition := in.TransitionType != "" && in.TransitionType != "none" && in.TransitionDur > 0 && len(in.Clips) > 1
	transFrames := fcpxmlFrames(in.TransitionDur, fps, true)
	if !hasTransition {
		transFrames = 0
	}

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString("<!DOCTYPE fcpxml>\n")
	b.WriteString(`<fcpxml version="1.9">` + "\n")
	b.WriteString("  <resources>\n")
	fmt.Fprintf(
		&b,
		`    <format id="r1" name="%s" frameDuration="%s" width="%d" height="%d" colorSpace="1-1-1 (Rec. 709)"/>`+"\n",
		xmlAttrEscape(formatName),
		frameDur,
		in.Width,
		in.Height,
	)

	nextResID := 2
	clipResIDs := make([]string, len(in.Clips))
	for i, c := range in.Clips {
		resID := fmt.Sprintf("r%d", nextResID)
		nextResID++
		clipResIDs[i] = resID
		srcFrames := fcpxmlFrames(c.SourceDurationSec, fps, false)
		audioAttrs := ""
		if c.HasAudio {
			audioAttrs = ` hasAudio="1" audioSources="1" audioChannels="2" audioRate="48000"`
		}
		fmt.Fprintf(
			&b,
			`    <asset id="%s" name="%s" start="0s" duration="%s" hasVideo="1" format="r1"%s>`+"\n",
			resID,
			xmlAttrEscape(c.FileName),
			fcpxmlRational(srcFrames, fps),
			audioAttrs,
		)
		fmt.Fprintf(
			&b,
			`      <media-rep kind="original-media" src="%s"/>`+"\n",
			xmlAttrEscape(hnLocalFileURI(c.FinalAbsPath)),
		)
		b.WriteString("    </asset>\n")
	}

	audioResIDs := make([]string, len(in.AudioTracks))
	for i, a := range in.AudioTracks {
		resID := fmt.Sprintf("r%d", nextResID)
		nextResID++
		audioResIDs[i] = resID
		srcDur := a.DurationSec
		if srcDur < a.ClipDurationSec {
			srcDur = a.ClipDurationSec
		}
		srcFrames := fcpxmlFrames(srcDur, fps, false)
		fmt.Fprintf(
			&b,
			`    <asset id="%s" name="%s" start="0s" duration="%s" hasVideo="0" hasAudio="1" audioSources="1" audioChannels="2" audioRate="48000">`+"\n",
			resID,
			xmlAttrEscape(a.FileName),
			fcpxmlRational(srcFrames, fps),
		)
		fmt.Fprintf(
			&b,
			`      <media-rep kind="original-media" src="%s"/>`+"\n",
			xmlAttrEscape(hnLocalFileURI(a.FinalAbsPath)),
		)
		b.WriteString("    </asset>\n")
	}

	var transEffectID string
	if hasTransition && transFrames > 0 {
		transEffectID = fmt.Sprintf("r%d", nextResID)
		nextResID++
		fmt.Fprintf(
			&b,
			`    <effect id="%s" name="Cross Dissolve" uid=".../Transitions.localized/Dissolves.localized/Cross Dissolve.localized/Cross Dissolve.motn"/>`+"\n",
			transEffectID,
		)
	}
	b.WriteString("  </resources>\n")

	safeProjName := xmlAttrEscape(in.ProjectName)

	type spineClipLayout struct {
		clip            hnFCPXMLClipSpec
		resID           string
		offsetFrames    int64
		clipStartFrames int64
		clipDurFrames   int64
		transBeforeAt   int64
		hasTransBefore  bool
	}
	layouts := make([]spineClipLayout, len(in.Clips))
	var cursorFrames int64
	for i, c := range in.Clips {
		startFrames := fcpxmlFrames(c.TrimInSec, fps, true)
		durFrames := fcpxmlFrames(c.EffectiveDurSec, fps, false)
		clipStartFrames := startFrames
		clipDurFrames := durFrames
		if transFrames > 0 {
			if i > 0 {
				clipStartFrames += transFrames
				clipDurFrames -= transFrames
			}
			if i < len(in.Clips)-1 {
				clipDurFrames -= transFrames
			}
			if clipDurFrames < 1 {
				clipDurFrames = 1
			}
		}

		var transBeforeAt int64
		hasTransBefore := i > 0 && transFrames > 0
		if hasTransBefore {
			transBeforeAt = cursorFrames
			cursorFrames += transFrames
		}
		layouts[i] = spineClipLayout{
			clip:            c,
			resID:           clipResIDs[i],
			offsetFrames:    cursorFrames,
			clipStartFrames: clipStartFrames,
			clipDurFrames:   clipDurFrames,
			transBeforeAt:   transBeforeAt,
			hasTransBefore:  hasTransBefore,
		}
		cursorFrames += clipDurFrames
	}

	// Anchor each connected audio clip to the spine clip covering its timeline start so
	// child offset always falls inside the parent <asset-clip>'s media time range.
	type anchoredAudio struct {
		spec        hnFCPXMLAudioTrackSpec
		resID       string
		childOffset int64
	}
	audioByClipIdx := make(map[int][]anchoredAudio)
	for j, a := range in.AudioTracks {
		if len(layouts) == 0 {
			continue
		}
		audioStartFrames := fcpxmlFrames(a.TimelineStart, fps, true)
		anchorIdx := 0
		for i, lay := range layouts {
			if audioStartFrames >= lay.offsetFrames {
				anchorIdx = i
			}
		}
		parent := layouts[anchorIdx]
		relFrames := audioStartFrames - parent.offsetFrames
		if relFrames < 0 {
			relFrames = 0
		}
		if relFrames >= parent.clipDurFrames {
			relFrames = parent.clipDurFrames - 1
		}
		audioByClipIdx[anchorIdx] = append(audioByClipIdx[anchorIdx], anchoredAudio{
			spec:        a,
			resID:       audioResIDs[j],
			childOffset: parent.clipStartFrames + relFrames,
		})
	}

	// Build spine XML with exact frame-aligned offsets and durations.
	var spine strings.Builder
	for i, lay := range layouts {
		if lay.hasTransBefore {
			fmt.Fprintf(
				&spine,
				`            <transition name="Cross Dissolve" offset="%s" duration="%s">`+"\n",
				fcpxmlRational(lay.transBeforeAt, fps),
				fcpxmlRational(transFrames, fps),
			)
			fmt.Fprintf(
				&spine,
				`              <filter-video ref="%s" name="Cross Dissolve"/>`+"\n",
				transEffectID,
			)
			spine.WriteString("            </transition>\n")
		}

		clipName := lay.clip.Name
		if strings.TrimSpace(clipName) == "" {
			clipName = lay.clip.FileName
		}

		attached := audioByClipIdx[i]
		if len(attached) == 0 {
			fmt.Fprintf(
				&spine,
				`            <asset-clip ref="%s" offset="%s" name="%s" start="%s" duration="%s" tcFormat="NDF"/>`+"\n",
				lay.resID,
				fcpxmlRational(lay.offsetFrames, fps),
				xmlAttrEscape(clipName),
				fcpxmlRational(lay.clipStartFrames, fps),
				fcpxmlRational(lay.clipDurFrames, fps),
			)
		} else {
			fmt.Fprintf(
				&spine,
				`            <asset-clip ref="%s" offset="%s" name="%s" start="%s" duration="%s" tcFormat="NDF">`+"\n",
				lay.resID,
				fcpxmlRational(lay.offsetFrames, fps),
				xmlAttrEscape(clipName),
				fcpxmlRational(lay.clipStartFrames, fps),
				fcpxmlRational(lay.clipDurFrames, fps),
			)
			for _, item := range attached {
				a := item.spec
				audioDurFrames := fcpxmlFrames(a.ClipDurationSec, fps, false)
				role := a.Role
				if role == "" {
					role = "music"
				}
				if math.Abs(a.Volume-1.0) > 0.01 {
					fmt.Fprintf(
						&spine,
						`              <asset-clip ref="%s" lane="%d" offset="%s" name="%s" start="0s" duration="%s" role="%s" tcFormat="NDF">`+"\n",
						item.resID,
						a.Lane,
						fcpxmlRational(item.childOffset, fps),
						xmlAttrEscape(a.Name),
						fcpxmlRational(audioDurFrames, fps),
						xmlAttrEscape(role),
					)
					fmt.Fprintf(
						&spine,
						`                <adjust-volume amount="%s"/>`+"\n",
						fcpxmlVolumeDB(a.Volume),
					)
					spine.WriteString("              </asset-clip>\n")
				} else {
					fmt.Fprintf(
						&spine,
						`              <asset-clip ref="%s" lane="%d" offset="%s" name="%s" start="0s" duration="%s" role="%s" tcFormat="NDF"/>`+"\n",
						item.resID,
						a.Lane,
						fcpxmlRational(item.childOffset, fps),
						xmlAttrEscape(a.Name),
						fcpxmlRational(audioDurFrames, fps),
						xmlAttrEscape(role),
					)
				}
			}
			spine.WriteString("            </asset-clip>\n")
		}
	}

	totalFrames := cursorFrames
	if totalFrames <= 0 {
		totalFrames = fcpxmlFrames(in.TotalDuration, fps, false)
	}

	b.WriteString("  <library>\n")
	fmt.Fprintf(&b, `    <event name="%s">`+"\n", safeProjName)
	fmt.Fprintf(&b, `      <project name="%s">`+"\n", safeProjName)
	fmt.Fprintf(
		&b,
		`        <sequence format="r1" duration="%s" tcStart="0s" tcFormat="NDF" audioLayout="stereo" audioRate="48k">`+"\n",
		fcpxmlRational(totalFrames, fps),
	)
	b.WriteString("          <spine>\n")
	b.WriteString(spine.String())
	b.WriteString("          </spine>\n")
	b.WriteString("        </sequence>\n")
	b.WriteString("      </project>\n")
	b.WriteString("    </event>\n")
	b.WriteString("  </library>\n")
	b.WriteString("</fcpxml>\n")
	return []byte(b.String())
}

func formatSRTTimestamp(seconds float64) string {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 0 {
		seconds = 0
	}
	totalMillis := int64(math.Round(seconds * 1000))
	ms := totalMillis % 1000
	totalSec := totalMillis / 1000
	sec := totalSec % 60
	totalMin := totalSec / 60
	min := totalMin % 60
	hr := totalMin / 60
	return fmt.Sprintf("%02d:%02d:%02d,%03d", hr, min, sec, ms)
}

// buildHNSRTSubtitles generates a standard UTF-8 SubRip (.srt) file from non-overlapping cues.
// Blank lines inside a cue are stripped defensively so SubRip cue boundaries cannot be corrupted.
func buildHNSRTSubtitles(cues []hnSubtitleCue) []byte {
	if len(cues) == 0 {
		return nil
	}
	var b strings.Builder
	index := 1
	for _, cue := range cues {
		if cue.EndSec <= cue.StartSec {
			continue
		}
		rawLines := strings.Split(strings.ReplaceAll(cue.Text, "\r", ""), "\n")
		nonEmpty := make([]string, 0, len(rawLines))
		for _, ln := range rawLines {
			if t := strings.TrimSpace(ln); t != "" {
				nonEmpty = append(nonEmpty, t)
			}
		}
		if len(nonEmpty) == 0 {
			continue
		}
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", index, formatSRTTimestamp(cue.StartSec), formatSRTTimestamp(cue.EndSec), strings.Join(nonEmpty, "\n"))
		index++
	}
	if index == 1 {
		return nil
	}
	return []byte(b.String())
}

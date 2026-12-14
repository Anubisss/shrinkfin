package jellyfin

import (
	"strings"

	"shrinkfin/internal/media"
)

// Source converts the first media source of an item to media.SourceInfo.
func (it *Item) Source() *media.SourceInfo {
	if len(it.MediaSources) == 0 {
		return nil
	}
	ms := it.MediaSources[0]
	s := &media.SourceInfo{
		MediaSourceID: ms.ID,
		Container:     ms.Container,
		Path:          ms.Path,
		Size:          ms.Size,
		Bitrate:       ms.Bitrate,
		Chapters:      len(it.Chapters),
		VideoIndex:    -1,
	}
	ticks := ms.RunTimeTicks
	if ticks == 0 {
		ticks = it.RunTimeTicks
	}
	s.Duration = float64(ticks) / 1e7

	for _, st := range ms.MediaStreams {
		switch st.Type {
		case "Video":
			if s.VideoIndex >= 0 {
				continue
			}
			s.VideoIndex = st.Index
			s.Width, s.Height = st.Width, st.Height
			s.VideoCodec = strings.ToLower(st.Codec)
			s.VideoProfile = st.Profile
			s.BitDepth = st.BitDepth
			s.FrameRate = st.AverageFrameRate
			if s.FrameRate == 0 {
				s.FrameRate = st.RealFrameRate
			}
			s.ColorTransfer = st.ColorTransfer
			s.ColorPrimaries = st.ColorPrimaries
			s.HDR = hdrFromStream(st)
		case "Audio":
			s.Audio = append(s.Audio, trackFromStream(st))
		case "Subtitle":
			s.Subtitles = append(s.Subtitles, trackFromStream(st))
		}
	}
	if s.VideoIndex < 0 {
		s.VideoIndex = 0
	}
	return s
}

func trackFromStream(st MediaStream) media.Track {
	lang := media.NormalizeLang(st.Language)
	return media.Track{
		Index:           st.Index,
		Codec:           strings.ToLower(st.Codec),
		Language:        lang,
		LanguageName:    media.LangName(lang),
		Title:           st.Title,
		DisplayTitle:    st.DisplayTitle,
		Profile:         st.Profile,
		Channels:        st.Channels,
		ChannelLayout:   strings.TrimSpace(st.ChannelLayout),
		Bitrate:         st.BitRate,
		Default:         st.IsDefault,
		Forced:          st.IsForced,
		HearingImpaired: st.IsHearingImpaired,
		External:        st.IsExternal,
	}
}

// hdrFromStream maps Jellyfin's VideoRangeType and DV fields to HDRInfo.
// Jellyfin 10.9+ values: SDR, HDR10, HDR10Plus, HLG, DOVI, DOVIWithHDR10,
// DOVIWithHLG, DOVIWithSDR, DOVIWithEL, DOVIWithHDR10Plus, DOVIWithELHDR10Plus,
// DOVIInvalid.
func hdrFromStream(st MediaStream) media.HDRInfo {
	rt := st.VideoRangeType
	h := media.HDRInfo{Format: media.HDRNone}
	switch {
	case strings.HasPrefix(rt, "DOVI") || st.DvProfile > 0:
		h.Format = media.DolbyVision
		h.DVProfile = st.DvProfile
		h.DVLevel = st.DvLevel
		h.DVCompat = st.DvBlSignalCompatibilityID
		h.HasEL = st.ElPresentFlag == 1 || strings.Contains(rt, "WithEL")
		h.HDR10Plus = st.Hdr10PlusPresentFlag || strings.Contains(rt, "HDR10Plus")
		// "DOVIInvalid" is typically a profile 8 stream with compatibility id
		// 0 (seen in some MP4 remuxes). If the transfer is PQ the base layer
		// is still usable HDR10, so treat it as P8.1-like HDR10 base.
		if h.DVProfile == 8 && h.DVCompat == 0 && st.ColorTransfer == "smpte2084" {
			h.DVCompat = 1
		}
		// Profile 7 is always dual layer with an HDR10 base; Jellyfin
		// sometimes reports odd profile numbers for TS sources, so trust the
		// compatibility id: 6 means Blu-ray (P7) with HDR10 base.
		if h.DVCompat == 6 && h.DVProfile != 7 {
			h.DVProfile = 7
			h.HasEL = true
		}
	case rt == "HDR10Plus":
		h.Format = media.HDR10Plus
	case rt == "HDR10" || st.ColorTransfer == "smpte2084":
		h.Format = media.HDR10
	case rt == "HLG" || st.ColorTransfer == "arib-std-b67":
		h.Format = media.HLG
	}
	h.Label = media.HDRLabel(h)
	return h
}

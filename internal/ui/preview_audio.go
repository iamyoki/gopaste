package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/audio"
	"github.com/nsgo-dev/nsgo/core"

	"gopaste/internal/domain/clip"
	"gopaste/internal/locales"
)

func (p *previewState) releaseAudio() {
	if p == nil {
		return
	}
	if p.audioScope != nil {
		scope := p.audioScope
		p.audioScope = nil
		p.audioPlayer = nil
		p.audioClipID = ""
		scope.Dispose()
	} else if p.audioPlayer != nil {
		p.audioPlayer.Close()
		p.audioPlayer = nil
		p.audioClipID = ""
	}
	if p.audioPlaying != nil && p.audioPlaying.GetUntracked() {
		p.audioPlaying.Set(false)
	}
	if p.audioPos != nil && p.audioPos.GetUntracked() != 0 {
		p.audioPos.Set(0)
	}
	if p.audioDur != nil && p.audioDur.GetUntracked() != 0 {
		p.audioDur.Set(0)
	}
	if p.audioErr != nil && p.audioErr.GetUntracked() != "" {
		p.audioErr.Set("")
	}
}

func (p *previewState) ensureAudioPlayer(cx *core.Scope, clipID, filePath string) *audio.Player {
	if p == nil || p.root == nil || filePath == "" {
		return nil
	}
	if !cx.Env().CanPlayAudio() {
		p.audioErr.Set(locales.PreviewAudioUnavailable(cx))
		return nil
	}
	if p.audioClipID == clipID && p.audioPlayer != nil {
		return p.audioPlayer
	}
	p.releaseAudio()
	var scope *core.Scope
	var player *audio.Player
	p.root.Run(func() {
		scope = p.root.Child()
		player = audio.NewPlayer(scope, audio.Source{URI: filePath}, audio.PlayerOptions{
			ProgressInterval: 200 * time.Millisecond,
			OnLoad: func(dur time.Duration) {
				if p.audioPlayer == player {
					p.audioDur.Set(dur)
				}
			},
			OnProgress: func(pos, dur time.Duration) {
				if p.audioPlayer == player {
					p.audioPos.Set(pos)
					if dur > 0 {
						p.audioDur.Set(dur)
					}
				}
			},
			OnPause: func(core.AudioPauseReason) {
				if p.audioPlayer == player {
					p.audioPlaying.Set(false)
				}
			},
			OnEnd: func() {
				if p.audioPlayer == player {
					p.audioPlaying.Set(false)
					p.audioPos.Set(0)
				}
			},
			OnError: func(err error) {
				if p.audioPlayer == player {
					p.audioPlaying.Set(false)
					msg := locales.PreviewAudioError(p.root)
					if err != nil && err.Error() != "" {
						msg = err.Error()
					}
					p.audioErr.Set(msg)
				}
			},
		})
	})
	p.audioScope = scope
	p.audioPlayer = player
	p.audioClipID = clipID
	return player
}

func (p *previewState) preloadAudio(cx *core.Scope, clipID, filePath string) {
	if p == nil || filePath == "" || !cx.Env().CanPlayAudio() {
		return
	}
	if p.audioClipID == clipID && p.audioPlayer != nil {
		return
	}
	if player := p.ensureAudioPlayer(cx, clipID, filePath); player != nil {
		player.Preload()
	}
}

func (p *previewState) toggleAudio(cx *core.Scope, c clip.Clip) {
	player := p.ensureAudioPlayer(cx, c.ID, c.FilePath)
	if player == nil {
		return
	}

	if p.audioPlaying.GetUntracked() {
		player.Pause()
		p.audioPlaying.Set(false)
		return
	}
	p.audioErr.Set("")
	player.Play(func(err error) {
		if p.audioPlayer != player {
			return
		}
		if err != nil {
			p.audioPlaying.Set(false)
			msg := locales.PreviewAudioError(p.root)
			if err.Error() != "" {
				msg = err.Error()
			}
			p.audioErr.Set(msg)
			return
		}
		p.audioPlaying.Set(true)
	})
}

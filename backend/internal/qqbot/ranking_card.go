package qqbot

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log/slog"
	"strconv"
	"sync"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// Noto Sans SC Medium subset. Include new template characters when editing the card.
//
//go:embed assets/ranking.ttf
var rankingFontData []byte

var rankingFont = sync.OnceValues(func() (*opentype.Font, error) { return opentype.Parse(rankingFontData) })

type rankingSnapshot struct {
	date    string // Empty only when rankings are disabled.
	entries []rankingEntry
}

func (b rankingSnapshot) text() string {
	if b.date == "" {
		return "今日排行榜暂未开启。"
	}
	return formatTodayRankings(b.date, b.entries)
}

func (s *Service) sendRanking(ctx context.Context, c Config, j Job, seq int, b rankingSnapshot) error {
	text := b.text()
	if b.date != "" {
		card, err := b.render()
		if err != nil {
			slog.Warn("qqbot ranking render failed, falling back to text", "error", err)
		} else if err = s.send(ctx, c, j, text, card, seq); err == nil {
			return nil
		} else {
			slog.Warn("qqbot ranking image delivery failed, falling back to text", "error", err)
		}
	}
	for _, chunk := range splitReply(text, 5-seq+1) {
		if err := s.sendFormatted(ctx, c, j, chunk, nil, seq); err != nil {
			return err
		}
		seq++
	}
	return nil
}

const rankingFooter = "仅展示脱敏邮箱和名次；奖励次日 00:10（北京时间）自动发放"

func (b rankingSnapshot) render() ([]byte, error) {
	f, err := rankingFont()
	if err != nil {
		return nil, err
	}
	// Faces have mutable rasterization state. Only share the parsed font.
	faces := make(map[int]font.Face)
	for _, size := range []int{24, 30, 34, 46} {
		face, err := opentype.NewFace(f, &opentype.FaceOptions{Size: float64(size), DPI: 72})
		if err != nil {
			return nil, err
		}
		defer func() { _ = face.Close() }()
		faces[size] = face
	}
	const width = 1120
	rows := 1
	for _, e := range b.entries {
		if e.Rank <= rankingTopN {
			rows = max(rows, e.Rank)
		}
	}
	height := 260 + rows*56
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	background := image.NewUniform(color.RGBA{245, 248, 252, 255})
	draw.Draw(canvas, canvas.Bounds(), background, image.Point{}, draw.Src)
	ink := image.NewUniform(color.RGBA{27, 42, 64, 255})
	muted := image.NewUniform(color.RGBA{69, 91, 118, 255})
	write := func(x, y, size int, src image.Image, text string) {
		d := font.Drawer{Dst: canvas, Src: src, Face: faces[size], Dot: fixed.P(x, y)}
		d.DrawString(text)
	}
	write(40, 70, 46, ink, "今日排行榜")
	date := b.date + "（北京时间）"
	write(width-40-font.MeasureString(faces[30], date).Ceil(), 68, 30, muted, date)
	for col, kind := range []string{"tokens", "amount"} {
		x := 40 + col*540
		draw.Draw(canvas, image.Rect(x-12, 106, x+512, height-80), image.White, image.Point{}, draw.Src)
		write(x+12, 158, 34, ink, rankingTitle(kind))
		found := false
		for _, entry := range b.entries {
			if entry.Kind != kind || entry.Rank < 1 || entry.Rank > rankingTopN {
				continue
			}
			found = true
			label := maskRankingEmail(entry.Email)
			// Preserve international addresses in text instead of emitting missing glyphs.
			for _, r := range label {
				if _, ok := faces[30].GlyphAdvance(r); !ok {
					return nil, errors.New("ranking font lacks email glyph")
				}
			}
			size := 30
			if font.MeasureString(faces[size], label).Ceil() > 420 {
				size = 24
			}
			if font.MeasureString(faces[size], label).Ceil() > 420 {
				return nil, errors.New("ranking email exceeds column width")
			}
			y := 216 + (entry.Rank-1)*56
			rank := strconv.Itoa(entry.Rank)
			write(x+48-font.MeasureString(faces[30], rank).Ceil(), y, 30, muted, rank)
			write(x+72, y, size, ink, label)
		}
		if !found {
			write(x+12, 216, 30, muted, "暂无上榜账号。")
		}
	}
	write(40, height-30, 24, muted, rankingFooter)
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

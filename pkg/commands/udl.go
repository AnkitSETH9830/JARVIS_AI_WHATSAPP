package commands

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/polymorfa/hypermeow"
	waProto "github.com/polymorfa/hypermeow/binary/proto"
	"github.com/polymorfa/hypermeow/types"
	"google.golang.org/protobuf/proto"

	"whatsapp-bot/pkg/udl"
)

// -----------------------------------------------------------------------------
// Universal Downloader — imports the ankitseth.in/universal-downloader API
// (TikTok, Instagram, X, Facebook, YouTube, Reddit, Pinterest, Threads,
// Snapchat, Twitch, Vimeo, Dailymotion, Telegram, Spotify, any public page).
//
//   /dl <url>              read the link → title, uploader, quality list
//   /dl <url> <quality>    queue the download and deliver the file
//   /dl platforms          supported platforms
// -----------------------------------------------------------------------------

func udlClient() *udl.Client {
	return udl.New("")
}

func RegisterUDLCommands(r *CommandRegistry) {
	for _, p := range []string{"/dl", "/udl", "/download", "!udl", "/link"} {
		r.RegisterPrefix(p, handleUniversalDownload)
	}
	r.RegisterPrefix("/platforms", handleUDLPlatforms)
	r.RegisterPrefix("!platforms", handleUDLPlatforms)
}

func isUDLQualityToken(t string) bool {
	switch strings.ToLower(t) {
	case "audio", "best", "4k", "2k", "2160", "1440", "1080", "720", "480", "360", "240":
		return true
	}
	return false
}

func handleUDLPlatforms(c *CommandContext) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	list, err := udlClient().Platforms(ctx)
	if err != nil {
		return true, c.ReplyText("❌ Downloader API unreachable: " + err.Error())
	}
	var sb strings.Builder
	sb.WriteString("🌐 *Universal Downloader · Platforms*\n\n")
	for _, p := range list {
		hosts := strings.Join(p.Hosts, ", ")
		if hosts == "" {
			hosts = "any public link"
		}
		line := fmt.Sprintf("• *%s* — %s\n", p.Name, hosts)
		sb.WriteString(line)
	}
	sb.WriteString("\nUse `/dl <url>` to read a link.")
	return true, c.ReplyText(sb.String())
}

func handleUniversalDownload(c *CommandContext) (bool, error) {
	fields := strings.Fields(strings.TrimSpace(c.RawText))
	if len(fields) < 2 {
		return true, c.ReplyText("*Universal Downloader*\nUsage: `/dl <url> [quality]`\nExamples:\n`/dl <url>` — read the link\n`/dl <url> audio` — audio only\n`/dl <url> 720` — 720p video\n`/dl platforms` — supported sites")
	}

	if strings.ToLower(fields[1]) == "platforms" {
		return handleUDLPlatforms(c)
	}

	link := ""
	quality := ""
	for _, f := range fields[1:] {
		low := strings.ToLower(f)
		if strings.HasPrefix(low, "http") && link == "" {
			link = f
			continue
		}
		if isUDLQualityToken(low) && quality == "" {
			quality = low
		}
	}
	if link == "" {
		return true, c.ReplyText("⚠️ No link found. Usage: `/dl <url> [quality]`")
	}

	api := udlClient()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	info, err := api.Info(ctx, link)
	cancel()
	if err != nil {
		return true, c.ReplyText("❌ Could not read that link: " + err.Error())
	}

	title := info.Title
	if title == "" {
		title = info.Extractor
	}
	if title == "" {
		title = "media"
	}

	// Read-only: render the info card with the available qualities.
	if quality == "" {
		var sb strings.Builder
		sb.WriteString(fmt.Sprintf("🎬 *%s*\n", title))
		meta := []string{}
		if info.Uploader != "" {
			meta = append(meta, "👤 "+info.Uploader)
		}
		if info.Duration > 0 {
			meta = append(meta, "⏱ "+formatUDLDuration(info.Duration))
		}
		if info.Extractor != "" {
			meta = append(meta, "🧩 "+info.Extractor)
		}
		if len(meta) > 0 {
			sb.WriteString(strings.Join(meta, " · ") + "\n")
		}
		if len(info.Qualities) > 0 {
			labels := make([]string, 0, len(info.Qualities))
			for _, q := range info.Qualities {
				labels = append(labels, q.ID)
			}
			sb.WriteString("🎚 Qualities: `" + strings.Join(labels, "`, `") + "`\n")
		}
		sb.WriteString(fmt.Sprintf("\n*Download:* `/dl %s 720`\n*Audio only:* `/dl %s audio`\n*Best:* `/dl %s best`", link, link, link))
		return true, c.ReplyText(sb.String())
	}

	// Queue the job and deliver asynchronously.
	job, err := api.StartDownload(context.Background(), udl.DownloadRequest{
		URL:     info.DirectURL,
		Quality: quality,
		Title:   title,
		Single:  info.Single,
		Webpage: info.Webpage,
		Referer: info.Referer,
	})
	if err != nil {
		return true, c.ReplyText("❌ Could not start the download: " + err.Error())
	}
	if job.URL == "" {
		job.URL = link
	}

	cli := c.Client
	chat := c.ChatJID
	status, _ := cli.SendMessage(context.Background(), chat, &waProto.Message{
		Conversation: proto.String(fmt.Sprintf("⏳ *Queued:* %s\n🎚 %s · `%s`", title, quality, job.ID)),
	})
	statusID := ""
	if status.ID != "" {
		statusID = status.ID
	}

	go func() {
		edit := func(text string) {
			if statusID == "" {
				return
			}
			m := cli.BuildEdit(chat, statusID, &waProto.Message{Conversation: proto.String(text)})
			_, _ = cli.SendMessage(context.Background(), chat, m)
		}

		waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer waitCancel()

		lastPct := -1
		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-waitCtx.Done():
					return
				case <-time.After(3 * time.Second):
				}
				jobs, err := api.Jobs(context.Background())
				if err != nil {
					continue
				}
				for _, j := range jobs {
					if j.ID == job.ID && j.Status == "running" && int(j.Percent) != lastPct {
						lastPct = int(j.Percent)
						edit(fmt.Sprintf("⬇️ *%s*\n`%s` %.0f%% %s", title, quality, j.Percent, j.Size))
					}
				}
				if waitCtx.Err() != nil {
					return
				}
			}
		}()

		final, err := api.Wait(waitCtx, job.ID, 2*time.Second)
		waitCancel()
		<-done

		if err != nil {
			edit(fmt.Sprintf("❌ *Download failed:* %s\n%s", title, err.Error()))
			return
		}
		if final.FileName == "" {
			edit(fmt.Sprintf("❌ *%s* — no file returned by the downloader.", title))
			return
		}

		edit(fmt.Sprintf("📤 *Delivering:* %s", title))
		fileCtx, fileCancel := context.WithTimeout(context.Background(), 3*time.Minute)
		data, _, fetchErr := api.FetchFile(fileCtx, final.FileName)
		fileCancel()
		if fetchErr != nil {
			edit(fmt.Sprintf("❌ *Could not fetch the file:* %v", fetchErr))
			return
		}
		if len(data) == 0 {
			edit("❌ Downloader returned an empty file.")
			return
		}

		sendErr := sendUDLMedia(cli, chat, final.FileName, data, title)
		if sendErr != nil {
			edit(fmt.Sprintf("❌ *Send failed:* %v", sendErr))
			return
		}
		edit(fmt.Sprintf("✅ *Delivered:* %s", title))
	}()

	return true, nil
}

func formatUDLDuration(secs float64) string {
	s := int(secs)
	if s <= 0 {
		return "0:00"
	}
	h := s / 3600
	m := (s % 3600) / 60
	sec := s % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}

func audioMimeForExt(ext string) string {
	switch ext {
	case ".mp3":
		return "audio/mpeg"
	case ".m4a":
		return "audio/mp4"
	case ".ogg", ".opus":
		return "audio/ogg; codecs=opus"
	case ".wav":
		return "audio/wav"
	case ".aac":
		return "audio/aac"
	}
	return "audio/mpeg"
}

// sendUDLMedia uploads bytes to WhatsApp and sends them with the right type.
func sendUDLMedia(cli *whatsmeow.Client, chat types.JID, fileName string, data []byte, title string) error {
	ext := strings.ToLower(filepath.Ext(fileName))
	size := uint64(len(data))
	const maxMedia = 64 << 20
	caption := title

	switch {
	case (ext == ".jpg" || ext == ".jpeg" || ext == ".png" || ext == ".webp") && len(data) <= maxMedia:
		up, err := cli.Upload(context.Background(), data, whatsmeow.MediaImage)
		if err != nil {
			return err
		}
		mime := "image/jpeg"
		switch ext {
		case ".png":
			mime = "image/png"
		case ".webp":
			mime = "image/webp"
		}
		msg := &waProto.Message{ImageMessage: &waProto.ImageMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String(mime),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(size),
			Caption:       proto.String(caption),
		}}
		_, err = cli.SendMessage(context.Background(), chat, msg)
		return err

	case (ext == ".mp4" || ext == ".mov" || ext == ".webm" || ext == ".mkv") && len(data) <= maxMedia:
		up, err := cli.Upload(context.Background(), data, whatsmeow.MediaVideo)
		if err != nil {
			return err
		}
		msg := &waProto.Message{VideoMessage: &waProto.VideoMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String("video/mp4"),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(size),
			Caption:       proto.String(caption),
		}}
		_, err = cli.SendMessage(context.Background(), chat, msg)
		return err

	case (ext == ".mp3" || ext == ".m4a" || ext == ".ogg" || ext == ".opus" || ext == ".wav" || ext == ".aac") && len(data) <= maxMedia:
		up, err := cli.Upload(context.Background(), data, whatsmeow.MediaAudio)
		if err != nil {
			return err
		}
		msg := &waProto.Message{AudioMessage: &waProto.AudioMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String(audioMimeForExt(ext)),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(size),
		}}
		_, err = cli.SendMessage(context.Background(), chat, msg)
		return err

	default:
		up, err := cli.Upload(context.Background(), data, whatsmeow.MediaDocument)
		if err != nil {
			return err
		}
		docName := fileName
		if docName == "" {
			docName = "download.bin"
		}
		msg := &waProto.Message{DocumentMessage: &waProto.DocumentMessage{
			URL:           proto.String(up.URL),
			DirectPath:    proto.String(up.DirectPath),
			MediaKey:      up.MediaKey,
			Mimetype:      proto.String("application/octet-stream"),
			FileEncSHA256: up.FileEncSHA256,
			FileSHA256:    up.FileSHA256,
			FileLength:    proto.Uint64(size),
			FileName:      proto.String(docName),
			Title:         proto.String(title),
			Caption:       proto.String(caption),
		}}
		_, err = cli.SendMessage(context.Background(), chat, msg)
		return err
	}
}

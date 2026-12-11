package fedvoice

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strings"

	"github.com/coder/websocket"
	"github.com/rock-lab/fedlite/internal/i18n"
)

const sampleRate = 16000
const pcmFrame = 3200 // 100 ms of mono PCM16

func Record(ctx context.Context, device string, emit func([]byte) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	input := []string{"-f", "pulse", "-i", "default"}
	switch runtime.GOOS {
	case "windows":
		if device == "" {
			result, _ := exec.CommandContext(ctx, "ffmpeg", "-hide_banner", "-list_devices", "true",
				"-f", "dshow", "-i", "dummy").CombinedOutput()
			match := regexp.MustCompile(`"([^"\r\n]+)" \(audio\)`).FindSubmatch(result)
			if len(match) > 0 {
				device = string(match[1])
			}
		}
		input = []string{"-f", "dshow", "-i", "audio=" + device}
	case "darwin":
		if device == "" {
			device = ":0"
		}
		input = []string{"-f", "avfoundation", "-i", device}
	default:
		if strings.HasPrefix(device, "alsa:") {
			input = []string{"-f", "alsa", "-i", strings.TrimPrefix(device, "alsa:")}
		} else if device != "" {
			input[3] = device
		}
	}
	args := append([]string{"-hide_banner", "-loglevel", "error", "-nostdin"}, input...)
	args = append(args, "-ar", "16000", "-ac", "1", "-flush_packets", "1", "-f", "s16le", "pipe:1")
	command := exec.CommandContext(ctx, "ffmpeg", args...)
	out, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	var diagnostics bytes.Buffer
	command.Stderr = &diagnostics
	if err := command.Start(); err != nil {
		return fmt.Errorf("%s: %w", i18n.T("voice_mic_error", "Microphone capture failed"), err)
	}
	frame := make([]byte, pcmFrame)
	for {
		count, readErr := io.ReadFull(out, frame)
		count -= count % 2
		if count > 0 {
			if err := emit(frame[:count]); err != nil {
				cancel()
				_ = command.Wait()
				return err
			}
		}
		if readErr != nil {
			break
		}
	}
	err = command.Wait()
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %s", i18n.T("voice_mic_error", "Microphone capture failed"), strings.TrimSpace(diagnostics.String()))
	}
	return nil
}

func WAV(pcm []byte) []byte {
	wav := make([]byte, 44+len(pcm))
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(pcm)+36))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], sampleRate)
	binary.LittleEndian.PutUint32(wav[28:], sampleRate*2)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(pcm)))
	copy(wav[44:], pcm)
	return wav
}

type WakewordStream struct {
	conn *websocket.Conn
}

func (c *Client) Wakeword(ctx context.Context) (*WakewordStream, error) {
	endpoint := "ws" + strings.TrimPrefix(c.endpoint, "http") + "/v1/audio/wakeword"
	header := make(http.Header)
	header.Set("Authorization", "Bearer "+c.token)
	conn, _, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: c.http, HTTPHeader: header})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(4096)
	return &WakewordStream{conn}, nil
}

func (s *WakewordStream) Close() { _ = s.conn.CloseNow() }

func (s *WakewordStream) Send(ctx context.Context, frame []byte) error {
	return s.conn.Write(ctx, websocket.MessageBinary, frame)
}

func (s *WakewordStream) Reset(ctx context.Context) error {
	return s.conn.Write(ctx, websocket.MessageText, []byte("reset"))
}

type WakewordEvent struct {
	Text, Action, Target string
}

func (s *WakewordStream) Configure(ctx context.Context, triggers map[string]string, names []string) error {
	data, err := json.Marshal(struct {
		Triggers map[string]string `json:"triggers,omitempty"`
		Agents   []string          `json:"agents,omitempty"`
	}{triggers, names})
	if err != nil {
		return err
	}
	return s.conn.Write(ctx, websocket.MessageText, data)
}

func (s *WakewordStream) Read(ctx context.Context) (WakewordEvent, error) {
	var event WakewordEvent
	_, data, err := s.conn.Read(ctx)
	if err != nil {
		return event, err
	}
	err = json.Unmarshal(data, &event)
	return event, err
}

func ReadVoiceSample(source io.Reader) ([]byte, error) {
	const referenceLimit = 2 << 20
	data, err := io.ReadAll(io.LimitReader(source, referenceLimit+1))
	if err != nil {
		return nil, err
	}
	if len(data) < 44 || len(data) > referenceLimit || string(data[:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, errors.New(i18n.T("voice_reference_format", "Use a WAV voice reference of at most 2 MiB."))
	}
	return data, nil
}

func (c *Client) Design(ctx context.Context, sample, directions string) ([]byte, error) {
	resp, err := c.voiceJSON(ctx, http.MethodPost, "/v1/audio/design", map[string]string{"input": sample, "instructions": directions})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return ReadVoiceSample(resp.Body)
}

func (c *Client) SaveVoice(ctx context.Context, name string, wav []byte, sample string) error {
	resp, err := c.voiceJSON(ctx, http.MethodPut, "/v1/voices/"+name+"/design", map[string]any{"audio": wav, "sample": sample})
	if err == nil {
		resp.Body.Close()
	}
	return err
}

func (c *Client) voiceJSON(ctx context.Context, method, path string, payload any) (*http.Response, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return c.request(ctx, method, path, "application/json", bytes.NewReader(data))
}

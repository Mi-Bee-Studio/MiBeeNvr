// SPDX-License-Identifier: MIT
//
// Xiaomi CS2 channel-1 RDT (reliable data: SD card file list and event types)
// and MISS PLAYBACK_REQ 0x10D. Protocol facts documented by community MIT
// implementations (genosajd/xiaomi-pc-view) and the public Mi Home plugin API.

package xiaomi

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"
)

const (
	rdtFileList   = 6
	rdtEventTypes = 11
	constRDTReq   = 24
	maxRDTSize    = 16 << 20
)

// SDFile is one recording segment on the camera's SD card.
type SDFile struct {
	Start    int64 `json:"start"` // unix seconds
	Duration int64 `json:"duration"`
	Motion   bool  `json:"motion"`
	Saved    bool  `json:"saved"`
}

// SDEvent is an event type reported for an SD card recording.
type SDEvent struct {
	Start int64 `json:"start"`
	Type  int   `json:"type"`
}

// Event types of SD card recordings (Hualai/CW camera codes).
const (
	SDEventObjectMotion      = 0
	SDEventPeopleMotion      = 1
	SDEventCat               = 2
	SDEventDog               = 3
	SDEventFace              = 4
	SDEventKnownFace         = 5
	SDEventBabyCry           = 7
	SDEventAI                = 8
	SDEventPersonApproaching = 17
	SDEventCarDetected       = 19
	SDEventFenceIn           = 20
	SDEventFenceOut          = 21
)

type rdtConn interface {
	ReadRDT() ([]byte, error)
	WriteRDT([]byte) error
}

// startRDTLoop drains channel 1 so unread RDT messages never stall the session
// and hands decrypted messages to the waiting rdtRequest.
func (c *MISSClient) startRDTLoop() {
	conn, ok := c.Conn.(rdtConn)
	if !ok {
		return
	}
	c.rdtMu.Lock()
	if c.rdt != nil {
		c.rdtMu.Unlock()
		return
	}
	c.rdt = make(chan []byte, 64)
	ch := c.rdt
	c.rdtMu.Unlock()

	go func() {
		defer close(ch)
		for {
			msg, err := conn.ReadRDT()
			if err != nil {
				return
			}
			plain, err := Decode(msg, c.key)
			if err != nil {
				continue
			}
			select {
			case ch <- plain:
			default: // nobody is waiting: drop oldest to keep the channel alive
				select {
				case <-ch:
				default:
				}
				select {
				case ch <- plain:
				default:
				}
			}
		}
	}()
}

// rdtRequest sends one RDT command and hands complete paged answers to page
// until it returns true. Response format: [cmd LE][size LE][status LE][data],
// split across ~2KB channel-1 messages.
func (c *MISSClient) rdtRequest(cmd uint32, req []byte, timeout time.Duration, page func([]byte) bool) error {
	if _, ok := c.Conn.(rdtConn); !ok {
		return errors.New("xiaomi: RDT only over CS2")
	}
	c.rdtMu.Lock()
	ch := c.rdt
	c.rdtMu.Unlock()
	if ch == nil {
		return errors.New("xiaomi: RDT channel not initialized")
	}
	enc, err := Encode(req, c.key)
	if err != nil {
		return err
	}
	if err := c.Conn.(rdtConn).WriteRDT(enc); err != nil {
		return err
	}

	var data []byte
	size := -1
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case msg, ok := <-ch:
			if !ok {
				return fmt.Errorf("xiaomi: RDT %d: session closed", cmd)
			}
			if size < 0 {
				if len(msg) < 12 || binary.LittleEndian.Uint32(msg) != cmd {
					continue
				}
				size = int(binary.LittleEndian.Uint32(msg[4:]))
				if size < 0 || size > maxRDTSize {
					return fmt.Errorf("xiaomi: RDT %d: invalid size %d", cmd, size)
				}
				data = make([]byte, 0, size)
				msg = msg[12:]
			}
			data = append(data, msg...)
			if len(data) < size {
				continue
			}
			if page(data[:size]) {
				return nil
			}
			size = -1 // wait for next page
		case <-timer.C:
			return fmt.Errorf("xiaomi: RDT %d: no answer", cmd)
		}
	}
}

// SDFiles lists the camera's SD card recordings (oldest first).
func (c *MISSClient) SDFiles(timeout time.Duration) ([]SDFile, error) {
	req := make([]byte, constRDTReq) // camera channel at offset 16 = 0
	binary.LittleEndian.PutUint32(req, rdtFileList)
	var data []byte
	err := c.rdtRequest(rdtFileList, req, timeout, func(answer []byte) bool {
		data = answer
		return true
	})
	if err != nil {
		return nil, err
	}
	return parseSDFiles(data), nil
}

// SDEvents lists the event types of SD card recordings for a day ("YYYYMMDD"
// or "" for all days), paging until the last page is received.
func (c *MISSClient) SDEvents(day string, timeout time.Duration) ([]SDEvent, error) {
	param, _ := json.Marshal(map[string]string{"mac": "F1F2F3F4F5F6", "time": day, "channel": "0"})
	n := (len(param) + 3) &^ 3
	req := make([]byte, 8+n)
	binary.LittleEndian.PutUint32(req, rdtEventTypes)
	binary.LittleEndian.PutUint32(req[4:], uint32(n))
	copy(req[8:], param)

	var out []SDEvent
	err := c.rdtRequest(rdtEventTypes, req, timeout, func(answer []byte) bool {
		events, last := parseSDEvents(answer)
		out = append(out, events...)
		return last
	})
	if err != nil {
		return nil, err
	}
	return mergeSDEvents(out), nil
}

// parseSDFiles parses 8-byte entries: start (uint32 LE), duration (0 => 60s),
// motion flag, saved flag, deleting flag.
func parseSDFiles(b []byte) []SDFile {
	var out []SDFile
	for ; len(b) >= 8; b = b[8:] {
		start := int64(binary.LittleEndian.Uint32(b))
		if start == 0 || b[7] != 0 {
			continue
		}
		d := int64(b[4])
		if d == 0 {
			d = 60
		}
		out = append(out, SDFile{Start: start, Duration: d, Motion: b[5] == 1, Saved: b[6] != 0})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start < out[j].Start })
	return out
}

// parseSDEvents parses one event page: 12-byte header + 32-byte events
// (start uint64 LE, type uint32 LE).
func parseSDEvents(b []byte) (events []SDEvent, last bool) {
	if len(b) < 12 {
		return nil, true
	}
	total := binary.LittleEndian.Uint32(b[4:])
	index := binary.LittleEndian.Uint32(b[8:])
	for p := 44; p+32 <= len(b); p += 32 {
		start := int64(binary.LittleEndian.Uint64(b[p:]))
		if start == 0 {
			continue
		}
		events = append(events, SDEvent{Start: start, Type: int(binary.LittleEndian.Uint32(b[p+8:]))})
	}
	return events, index >= total || total == 0
}

func mergeSDEvents(in []SDEvent) []SDEvent {
	sort.Slice(in, func(i, j int) bool {
		if in[i].Start != in[j].Start {
			return in[i].Start < in[j].Start
		}
		return in[i].Type > in[j].Type
	})
	var out []SDEvent
	for _, e := range in {
		if len(out) == 0 || out[len(out)-1].Start != e.Start {
			out = append(out, e)
		}
	}
	return out
}

// PlaybackResponse is the parsed 0x10E response to a playback request.
type PlaybackResponse struct {
	ID        int64  `json:"id"`
	Status    string `json:"status"`
	StartTime int64  `json:"starttime"`
	Duration  int64  `json:"duration"`
}

// BuildPlaybackParams creates the MISS_CMD_PLAYBACK_REQ (0x10D) JSON payload.
// The camera only starts playback at the exact start of an SD file (~60s), so
// callers typically pass a candidate file start; speed is 1/2/4/8/16.
func BuildPlaybackParams(start int64, speed int, channel string) string {
	if speed <= 0 {
		speed = 1
	}
	if channel == "" {
		channel = "0"
	}
	return fmt.Sprintf(
		`{"sessionid":%d,"starttime":%d,"endtime":0,"autoswitchtolive":0,"offset":0,"speed":%d,"avchannelmerge":1,"channel":"%s"}`,
		start, start, speed, channel)
}

// StartPlayback switches the existing MISS session from live to SD-card
// playback at unix start (exact file start) and waits for 0x10E.
func (c *MISSClient) StartPlayback(at int64, speed int, channel string, timeout time.Duration) (PlaybackResponse, error) {
	sub := c.SubscribeCommands()
	defer c.UnsubscribeCommands(sub)
	if err := c.Command(missCmdPlaybackReq, []byte(BuildPlaybackParams(at, speed, channel))); err != nil {
		return PlaybackResponse{}, err
	}
	if !c.commandLoopActive() {
		// Hermetic test clients without a command loop pump one response.
		go func() { _, _, _ = c.readCommand() }()
	}
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case msg := <-sub:
			if msg.Cmd != missCmdPlaybackRes {
				continue
			}
			var resp PlaybackResponse
			if err := json.Unmarshal(bytes.TrimRight(msg.Data, "\x00 "), &resp); err != nil {
				return PlaybackResponse{}, fmt.Errorf("xiaomi: parse playback response: %w", err)
			}
			return resp, nil
		case <-timer.C:
			return PlaybackResponse{}, fmt.Errorf("xiaomi: no playback response 0x%x", missCmdPlaybackRes)
		}
	}
}

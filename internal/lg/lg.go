// Package lg speaks SSAP, the language of LG's webOS sets: JSON over a WebSocket.
//
// Written from the facts in aiowebostv (Apache-2.0), lgtv2 (MIT) and LG's own Connect SDK (Apache-2.0). No code is copied. See
// docs/DESIGN.md.
package lg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/coder/websocket"
	"github.com/mathias7799/barbox-tv/internal/private"
	"github.com/mathias7799/barbox-tv/internal/tv"
)

const Brand = "lg"

// maxMessage is far above the longest answer we ask for, the list of inputs.
const maxMessage = 256 << 10

// The orders we give. Nothing else is ever sent.
const (
	getPowerState = "ssap://com.webos.service.tvpower/power/getPowerState"
	getForeground = "ssap://com.webos.applicationManager/getForegroundAppInfo"
	getConnection = "ssap://com.webos.service.connectionmanager/getinfo"
	getSystemInfo = "ssap://system/getSystemInfo"
	turnOff       = "ssap://system/turnOff"
	getInputs     = "ssap://tv/getExternalInputList"
	switchInput   = "ssap://tv/switchInput"
	getVolume     = "ssap://audio/getVolume"
	setVolume     = "ssap://audio/setVolume"
	volumeUp      = "ssap://audio/volumeUp"
	volumeDown    = "ssap://audio/volumeDown"
	setMute       = "ssap://audio/setMute"
)

// permissions is what the TV is asked for: only what the orders above need. The manifest is not signed. LG's test
// signature goes round in other programs and would make us "LG Remote App"; LG's own Connect SDK does without.
var permissions = []string{
	"CONTROL_POWER", "READ_POWER_STATE", "CONTROL_TV_POWER", "CONTROL_AUDIO", "CONTROL_INPUT_TV", "READ_INPUT_DEVICE_LIST",
	"READ_RUNNING_APPS", "READ_APP_STATUS", "READ_NETWORK_STATE", "LAUNCH",
}

type Driver struct {
	Dialer private.Dialer
	// Port is the encrypted one; OldPort is the one without, only for sets that have nothing else.
	Port, OldPort int
	// Wake sends Wake on LAN to the network cards of the TV at the address.
	Wake func(ctx context.Context, macs []string, address netip.Addr) error

	RequestTime time.Duration // for one answer
	AcceptTime  time.Duration // for somebody to accept on the TV, which gives up itself after two minutes
	OnTime      time.Duration // from Wake on LAN to a TV that says it is on
	OffTime     time.Duration
	Pause       time.Duration // between two looks
	WakeAgain   time.Duration // Wake on LAN gets no answer, and one packet is easily lost
}

func New(dialer private.Dialer, wake func(context.Context, []string, netip.Addr) error) *Driver {
	return &Driver{
		Dialer: dialer, Port: 3001, OldPort: 3000, Wake: wake,
		RequestTime: 10 * time.Second, AcceptTime: 130 * time.Second, OnTime: 20 * time.Second, OffTime: 10 * time.Second, Pause: time.Second, WakeAgain: 3 * time.Second,
	}
}

func (d *Driver) Brand() string { return Brand }

// message is everything SSAP says, in both directions.
type message struct {
	ID      string          `json:"id,omitempty"`
	Type    string          `json:"type"`
	URI     string          `json:"uri,omitempty"`
	Error   string          `json:"error,omitempty"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// parse reads one message. A TV may send the id as a number, and fields we do not know are passed over.
func parse(raw []byte) (message, error) {
	var in struct {
		ID      json.RawMessage `json:"id"`
		Type    string          `json:"type"`
		Error   json.RawMessage `json:"error"`
		Payload json.RawMessage `json:"payload"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return message{}, fmt.Errorf("%w: %w", tv.ErrProtocol, err)
	}
	return message{ID: text(in.ID), Type: in.Type, Error: tv.Clean(text(in.Error)), Payload: in.Payload}, nil
}

func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

type link struct {
	socket *websocket.Conn
	driver *Driver
	count  int
	hello  struct{ DeviceUUID string }
}

// refusal is an answer that says no. Code is the number LG puts first, such as 401 or 404.
type refusal struct {
	code int
	text string
}

func (r *refusal) Error() string { return "the TV said: " + r.text }

func newRefusal(s string) *refusal {
	number, _, _ := strings.Cut(s, " ")
	code, _ := strconv.Atoi(number)
	return &refusal{code, s}
}

func (d *Driver) dial(ctx context.Context, address netip.Addr, unencrypted bool, want string, seen *string) (*link, error) {
	ctx, cancel := context.WithTimeout(ctx, d.RequestTime)
	defer cancel()
	scheme, port := "wss", d.Port
	if unencrypted {
		scheme, port = "ws", d.OldPort
	}
	url := scheme + "://" + netip.AddrPortFrom(address, uint16(port)).String() + "/"
	socket, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPClient: d.Dialer.HTTP(private.TLS(want, seen))})
	if err != nil {
		return nil, meaning(err)
	}
	socket.SetReadLimit(maxMessage)
	l := &link{socket: socket, driver: d}
	// The greeting shows nothing on the TV, and tells which TV it is before our key is sent to it.
	if err := l.send(ctx, message{ID: "hello", Type: "hello", Payload: json.RawMessage("{}")}); err != nil {
		l.close()
		return nil, err
	}
	answer, err := l.await(ctx, "hello")
	if err != nil {
		l.close()
		return nil, err
	}
	if answer.Type != "hello" {
		l.close()
		return nil, fmt.Errorf("%w: no greeting", tv.ErrProtocol)
	}
	json.Unmarshal(answer.Payload, &l.hello) // without it the TV has no name of its own, which is allowed
	return l, nil
}

func (l *link) close() { l.socket.CloseNow() }

// meaning turns what the network says into what the rest of the program knows.
func meaning(err error) error {
	var network net.Error
	switch {
	case err == nil:
		return nil
	case errors.Is(err, tv.ErrCertificate), errors.Is(err, tv.ErrNotPrivate), errors.Is(err, tv.ErrUnreachable), errors.Is(err, context.Canceled):
		return err
	case errors.Is(err, websocket.ErrMessageTooBig), errors.Is(err, websocket.ErrBadStatus):
		return fmt.Errorf("%w: %w", tv.ErrProtocol, err)
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return fmt.Errorf("%w: %w", tv.ErrTimeout, err)
	}
	return fmt.Errorf("%w: %w", tv.ErrUnreachable, err)
}

func (l *link) send(ctx context.Context, m message) error {
	raw, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return meaning(l.socket.Write(ctx, websocket.MessageText, raw))
}

// await reads until the answer with the id comes. Others, and what is not JSON, are passed over, but not without end.
func (l *link) await(ctx context.Context, id string) (message, error) {
	for range 100 {
		kind, raw, err := l.socket.Read(ctx)
		if err != nil {
			return message{}, meaning(err)
		}
		if kind != websocket.MessageText {
			continue
		}
		if m, err := parse(raw); err == nil && m.ID == id {
			return m, nil
		}
	}
	return message{}, fmt.Errorf("%w: a hundred messages, and no answer", tv.ErrProtocol)
}

// register says who we are. person is nil when we are paired already; then a question on the TV means that we are not.
func (l *link) register(ctx context.Context, key string, person tv.Person) (string, error) {
	payload, err := json.Marshal(struct {
		Force    bool   `json:"forcePairing"`
		Type     string `json:"pairingType"`
		Key      string `json:"client-key,omitempty"`
		Manifest any    `json:"manifest"`
	}{false, "PROMPT", key, map[string]any{"manifestVersion": 1, "permissions": permissions}})
	if err != nil {
		return "", err
	}
	const id = "register_0"
	short, cancel := context.WithTimeout(ctx, l.driver.RequestTime)
	defer cancel()
	if err := l.send(short, message{ID: id, Type: "register", Payload: payload}); err != nil {
		return "", err
	}
	answer, err := l.await(short, id)
	if err != nil {
		return "", err
	}
	if answer.Type == "response" {
		var asks struct{ PairingType string }
		json.Unmarshal(answer.Payload, &asks)
		if asks.PairingType != "PROMPT" {
			return "", fmt.Errorf("%w: pairing %q", tv.ErrProtocol, tv.Clean(asks.PairingType))
		}
		if person == nil {
			return "", tv.ErrNotPaired
		}
		person.AcceptOnTV()
		long, cancel := context.WithTimeout(ctx, l.driver.AcceptTime)
		defer cancel()
		if answer, err = l.await(long, id); err != nil {
			return "", err
		}
	}
	switch answer.Type {
	case "registered":
		var given struct {
			Key string `json:"client-key"`
		}
		json.Unmarshal(answer.Payload, &given)
		if given.Key == "" {
			given.Key = key
		}
		if given.Key == "" || len(given.Key) > 1024 {
			return "", fmt.Errorf("%w: no key", tv.ErrProtocol)
		}
		return given.Key, nil
	case "error":
		no := newRefusal(answer.Error)
		if person != nil && no.code == 403 {
			return "", fmt.Errorf("%w: %w", tv.ErrRefused, no)
		}
		// A paired TV says no while it is starting, too, so this is not taken as "not paired".
		return "", no
	}
	return "", fmt.Errorf("%w: %q while pairing", tv.ErrProtocol, tv.Clean(answer.Type))
}

// request gives one order and reads the answer into result, which may be nil.
func (l *link) request(ctx context.Context, uri string, payload, result any) error {
	ctx, cancel := context.WithTimeout(ctx, l.driver.RequestTime)
	defer cancel()
	l.count++
	m := message{ID: fmt.Sprintf("barbox_%d", l.count), Type: "request", URI: uri}
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		m.Payload = raw
	}
	if err := l.send(ctx, m); err != nil {
		return err
	}
	answer, err := l.await(ctx, m.ID)
	if err != nil {
		return err
	}
	if answer.Type == "error" {
		return newRefusal(answer.Error)
	}
	var outcome struct {
		ReturnValue *bool
		ErrorText   string
	}
	if err := json.Unmarshal(answer.Payload, &outcome); err != nil {
		return fmt.Errorf("%w: %w", tv.ErrProtocol, err)
	}
	if outcome.ReturnValue != nil && !*outcome.ReturnValue {
		return newRefusal(tv.Clean(outcome.ErrorText))
	}
	if result != nil {
		if err := json.Unmarshal(answer.Payload, result); err != nil {
			return fmt.Errorf("%w: %w", tv.ErrProtocol, err)
		}
	}
	return nil
}

func (d *Driver) Identify(ctx context.Context, address netip.Addr) (string, error) {
	l, err := d.dial(ctx, address, false, "", nil)
	if closedPort(err) {
		l, err = d.dial(ctx, address, true, "", nil)
	}
	if err != nil {
		return "", err
	}
	defer l.close()
	return tv.Clean(l.hello.DeviceUUID), nil
}

// closedPort is a TV that is there and says no on that port. A TV that says nothing, or whose encryption fails, is not
// spoken to in the open instead.
func closedPort(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, windowsRefused)
}

const windowsRefused = syscall.Errno(10061) // WSAECONNREFUSED

func (d *Driver) Pair(ctx context.Context, address netip.Addr, person tv.Person) (tv.Set, error) {
	set := tv.Set{Brand: Brand, Address: address}
	l, err := d.dial(ctx, address, false, "", &set.Certificate)
	if closedPort(err) {
		set.Unencrypted, set.Certificate = true, ""
		l, err = d.dial(ctx, address, true, "", nil)
	}
	if err != nil {
		return tv.Set{}, err
	}
	defer l.close()
	set.Identity = tv.Clean(l.hello.DeviceUUID)
	if set.Key, err = l.register(ctx, "", person); err != nil {
		return tv.Set{}, err
	}
	// The rest is good to have. A TV that will not tell is paired all the same.
	var system struct{ ModelName string }
	if l.request(ctx, getSystemInfo, nil, &system) == nil {
		set.Model = tv.Clean(system.ModelName)
	}
	var network struct{ WiredInfo, WifiInfo struct{ MacAddress string } }
	if l.request(ctx, getConnection, nil, &network) == nil {
		for _, mac := range []string{network.WiredInfo.MacAddress, network.WifiInfo.MacAddress} {
			if parsed, err := net.ParseMAC(mac); err == nil && len(parsed) == 6 {
				set.MACs = append(set.MACs, parsed.String())
			}
		}
	}
	return set, nil
}

// open connects to a paired TV: the same certificate, then the same TV, and only then our key.
func (d *Driver) open(ctx context.Context, set tv.Set) (*link, error) {
	if !set.Unencrypted && set.Certificate == "" {
		return nil, tv.ErrCertificate
	}
	l, err := d.dial(ctx, set.Address, set.Unencrypted, set.Certificate, nil)
	if err != nil {
		return nil, err
	}
	if set.Identity != "" && tv.Clean(l.hello.DeviceUUID) != set.Identity {
		l.close()
		return nil, tv.ErrOtherTV
	}
	if _, err := l.register(ctx, set.Key, nil); err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

type foreground struct{ AppID string }

// isOn asks the TV. A set in standby may well answer, so an answer alone does not mean on.
func (l *link) isOn(ctx context.Context) (bool, error) {
	var power struct{ State, Processing string }
	err := l.request(ctx, getPowerState, nil, &power)
	var no *refusal
	if errors.As(err, &no) {
		// An older set, or one that keeps this to itself: something in front means on.
		var app foreground
		if err := l.request(ctx, getForeground, nil, &app); err != nil {
			return false, err
		}
		return app.AppID != "", nil
	}
	if err != nil {
		return false, err
	}
	return stateIsOn(power.State, power.Processing), nil
}

func stateIsOn(state, processing string) bool {
	switch state {
	case "", "Power Off", "Suspend", "Active Standby":
		return false
	}
	processing = strings.ToLower(processing)
	for _, off := range []string{"power off", "active standby", "suspend"} {
		if strings.Contains(processing, off) {
			return false
		}
	}
	return true
}

// openOn is open for a TV that has to be on for the order to make sense.
func (d *Driver) openOn(ctx context.Context, set tv.Set) (*link, error) {
	l, err := d.open(ctx, set)
	if err != nil {
		return nil, err
	}
	on, err := l.isOn(ctx)
	if err == nil && !on {
		err = tv.ErrOff
	}
	if err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

func (d *Driver) Status(ctx context.Context, set tv.Set) (tv.Status, error) {
	status := tv.Status{Volume: -1}
	l, err := d.open(ctx, set)
	if err != nil {
		return status, err
	}
	defer l.close()
	if status.On, err = l.isOn(ctx); err != nil || !status.On {
		return status, err
	}
	if inputs, err := l.inputs(ctx); err == nil {
		for _, in := range inputs {
			if in.Current {
				status.Input = in.Name
			}
		}
	}
	// Newer sets put the numbers one level down.
	type numbers struct {
		Volume     *int
		Muted      bool
		MuteStatus bool
	}
	var volume struct {
		numbers
		VolumeStatus *numbers
	}
	if err := l.request(ctx, getVolume, nil, &volume); err == nil {
		at := volume.numbers
		if volume.VolumeStatus != nil {
			at = *volume.VolumeStatus
		}
		if at.Volume != nil && *at.Volume >= 0 && *at.Volume <= 100 {
			status.Volume = *at.Volume
		}
		status.Muted = at.Muted || at.MuteStatus
	}
	return status, nil
}

func (d *Driver) Power(ctx context.Context, set tv.Set, on bool) error {
	if on {
		return d.turnOn(ctx, set)
	}
	return d.turnOff(ctx, set)
}

// look says whether the TV is on. A TV that does not answer is off, or on its way.
func (d *Driver) look(ctx context.Context, set tv.Set) (bool, error) {
	l, err := d.open(ctx, set)
	if err != nil {
		return false, err
	}
	defer l.close()
	return l.isOn(ctx)
}

func (d *Driver) turnOn(ctx context.Context, set tv.Set) error {
	on, err := d.look(ctx, set)
	if on || tv.Final(err) || ctx.Err() != nil {
		return err
	}
	if len(set.MACs) == 0 {
		return tv.ErrNoMAC
	}
	limited, cancel := context.WithTimeout(ctx, d.OnTime)
	defer cancel()
	var last error
	var sent time.Time
	for {
		if time.Since(sent) >= d.WakeAgain {
			if err := d.Wake(limited, set.MACs, set.Address); err != nil && sent.IsZero() {
				return err
			}
			sent = time.Now()
		}
		on, err := d.look(limited, set)
		if on {
			return nil
		}
		if tv.Final(err) {
			return err
		}
		if err != nil && limited.Err() == nil {
			last = err
		}
		if !wait(limited, d.Pause) {
			break
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if last != nil {
		return fmt.Errorf("%w: %w", tv.ErrDidNotTurnOn, last)
	}
	return tv.ErrDidNotTurnOn
}

func (d *Driver) turnOff(ctx context.Context, set tv.Set) error {
	l, err := d.openOn(ctx, set) // some sets turn on when an off order comes while they are off
	if errors.Is(err, tv.ErrOff) {
		return nil
	}
	if err != nil {
		return err
	}
	err = l.request(ctx, turnOff, nil, nil)
	l.close()
	var no *refusal
	if errors.As(err, &no) || ctx.Err() != nil {
		return err
	}
	// The TV may go before it has answered. What counts is that it is off.
	limited, cancel := context.WithTimeout(ctx, d.OffTime)
	defer cancel()
	for {
		on, err := d.look(limited, set)
		switch {
		case tv.Final(err):
			return err
		case limited.Err() != nil:
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return tv.ErrDidNotTurnOff
		case errors.Is(err, tv.ErrUnreachable), err == nil && !on:
			return nil
		}
		if !wait(limited, d.Pause) {
			return tv.ErrDidNotTurnOff
		}
	}
}

func wait(ctx context.Context, pause time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(pause):
		return true
	}
}

func (l *link) inputs(ctx context.Context) ([]tv.Input, error) {
	var list struct {
		Devices []struct {
			ID, Label, AppID string
			Port             int
		}
	}
	if err := l.request(ctx, getInputs, nil, &list); err != nil {
		return nil, err
	}
	var app foreground
	l.request(ctx, getForeground, nil, &app) // without it none is marked
	var inputs []tv.Input
	for _, device := range list.Devices {
		if device.ID == "" || device.ID != tv.Clean(device.ID) || len(inputs) == 32 {
			continue
		}
		in := tv.Input{ID: device.ID, Name: tv.Clean(device.Label), Port: device.Port, Current: device.AppID != "" && device.AppID == app.AppID}
		if in.Name == "" {
			in.Name = in.ID
		}
		inputs = append(inputs, in)
	}
	return inputs, nil
}

func (d *Driver) Inputs(ctx context.Context, set tv.Set) ([]tv.Input, error) {
	l, err := d.openOn(ctx, set)
	if err != nil {
		return nil, err
	}
	defer l.close()
	return l.inputs(ctx)
}

func (d *Driver) SetInput(ctx context.Context, set tv.Set, wanted string) error {
	l, err := d.openOn(ctx, set)
	if err != nil {
		return err
	}
	defer l.close()
	inputs, err := l.inputs(ctx)
	if err != nil {
		return err
	}
	in, err := tv.FindInput(inputs, wanted)
	if err != nil {
		return err
	}
	return l.request(ctx, switchInput, map[string]string{"inputId": in.ID}, nil)
}

func (d *Driver) Volume(ctx context.Context, set tv.Set, change tv.VolumeChange, level int) error {
	var uri string
	var payload any
	switch change {
	case tv.VolumeUp:
		uri = volumeUp
	case tv.VolumeDown:
		uri = volumeDown
	case tv.Mute, tv.Unmute:
		uri, payload = setMute, map[string]bool{"mute": change == tv.Mute}
	case tv.VolumeTo:
		if level < 0 || level > 100 {
			return tv.ErrNotSupported
		}
		uri, payload = setVolume, map[string]int{"volume": level}
	default:
		return tv.ErrNotSupported
	}
	l, err := d.openOn(ctx, set)
	if err != nil {
		return err
	}
	defer l.close()
	return l.request(ctx, uri, payload, nil)
}

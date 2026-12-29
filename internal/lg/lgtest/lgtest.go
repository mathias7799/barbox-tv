// Package lgtest is a stand-in for an LG webOS TV, for the tests only: SSAP over a WebSocket with a home-made certificate,
// a question on the screen, and the answers documented in aiowebostv, lgtv2 and Connect SDK. It is not a real TV: what it
// does not know about them, the tests cannot show.
package lgtest

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/mathias7799/barbox-tv/internal/googletv"
)

type TV struct {
	t           testing.TB
	at          string
	certificate tls.Certificate
	unencrypted bool

	mu     sync.Mutex
	server *http.Server
	orders []string // what was asked for, in order

	// Change these with Set. The first ones are what a person at the TV does.
	Answer     string        // "accept", "refuse", or "" when nobody does anything
	UUID       string        // the TV's own name; empty for a TV that has none
	Slow       time.Duration // before each answer
	Power      string        // what it says about itself: "Active", "Active Standby" and so on
	Processing string
	Deep       bool   // turned off means gone from the network
	StaysOn    bool   // an off order is answered, but does nothing
	Starting   int    // so many registrations are refused, as while a TV starts
	NoState    bool   // the power state is not told ("401 insufficient permissions")
	Raw        []byte // sent instead of every answer after the greeting
	Redirect   string // answered instead of a WebSocket
	Keys       map[string]bool
	App        string
	Volume     int
	Muted      bool
	OldVolume  bool   // an older set's answer about volume
	HangUpAt   string // the TV goes away when it gets this order
}

const (
	WiredMAC = "aa:bb:cc:00:00:01"
	WifiMAC  = "aa:bb:cc:00:00:02"
)

func New(t testing.TB, unencrypted bool) *TV {
	tvset := &TV{
		t: t, at: "127.0.0.1:0", unencrypted: unencrypted, certificate: Certificate(t), Answer: "accept", UUID: "uuid-of-the-first",
		Power: "Active", Keys: map[string]bool{}, App: "com.webos.app.hdmi1", Volume: 12,
	}
	tvset.Arrive()
	t.Cleanup(tvset.Leave)
	return tvset
}

func Certificate(t testing.TB) tls.Certificate {
	t.Helper()
	certificate, key, err := googletv.NewCertificate()
	if err != nil {
		t.Fatal(err)
	}
	pair, err := googletv.ParseCertificate(certificate, key)
	if err != nil {
		t.Fatal(err)
	}
	return pair
}

func (v *TV) Address() netip.AddrPort { return netip.MustParseAddrPort(v.at) }

func (v *TV) Set(change func(*TV)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	change(v)
}

// NewCertificate is what a factory reset, or somebody else at the same address, looks like.
func (v *TV) NewCertificate() {
	c := Certificate(v.t)
	v.Leave()
	v.Set(func(v *TV) { v.certificate = c })
	v.Arrive()
}

func (v *TV) Orders() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]string(nil), v.orders...)
}

// Arrive is a TV that comes on the network, at the address it had.
func (v *TV) Arrive() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.server != nil {
		return
	}
	listener, err := net.Listen("tcp", v.at)
	if err != nil {
		v.t.Error(err)
		return
	}
	v.at = listener.Addr().String()
	if !v.unencrypted {
		listener = tls.NewListener(listener, &tls.Config{Certificates: []tls.Certificate{v.certificate}, MaxVersion: tls.VersionTLS12})
	}
	v.server = &http.Server{Handler: v, ErrorLog: log.New(io.Discard, "", 0)}
	go v.server.Serve(listener)
}

// Leave is a TV that goes off the network.
func (v *TV) Leave() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.server != nil {
		v.server.Close()
		v.server = nil
	}
}

// MoveTo is a router that has given the TV another address. The port stays.
func (v *TV) MoveTo(ip string) {
	v.Leave()
	v.Set(func(v *TV) {
		v.at = netip.AddrPortFrom(netip.MustParseAddr(ip), netip.MustParseAddrPort(v.at).Port()).String()
	})
	v.Arrive()
}

func (v *TV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	v.mu.Lock()
	redirect := v.Redirect
	v.mu.Unlock()
	if redirect != "" {
		http.Redirect(w, r, redirect, http.StatusFound)
		return
	}
	socket, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer socket.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	registered := false
	for {
		_, raw, err := socket.Read(ctx)
		if err != nil {
			return
		}
		var in struct {
			ID, Type, URI string
			Payload       map[string]any
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			v.t.Errorf("the TV got something that is not JSON: %q", raw)
			return
		}
		v.mu.Lock()
		slow, instead, leave := v.Slow, v.Raw, in.URI != "" && in.URI == v.HangUpAt
		v.orders = append(v.orders, in.Type+" "+in.URI)
		v.mu.Unlock()
		time.Sleep(slow)
		if leave {
			go v.Leave()
			return
		}
		if instead != nil && in.Type != "hello" {
			socket.Write(ctx, websocket.MessageText, instead)
			continue
		}
		say := func(kind, no string, payload any) {
			answer := map[string]any{"id": in.ID, "type": kind, "payload": payload}
			if no != "" {
				answer["error"] = no
			}
			raw, _ := json.Marshal(answer)
			socket.Write(ctx, websocket.MessageText, raw)
		}
		switch {
		case in.Type == "hello":
			v.mu.Lock()
			about := map[string]any{"protocolVersion": 1, "deviceType": "tv", "deviceOS": "webOS", "deviceOSVersion": "6.0.0", "pairingTypes": []string{"PIN", "PROMPT", "COMBINED"}}
			if v.UUID != "" {
				about["deviceUUID"] = v.UUID
			}
			v.mu.Unlock()
			say("hello", "", about)
		case in.Type == "register":
			registered = v.register(in.Payload, say)
		case !registered:
			say("error", "401 insufficient permissions", map[string]any{})
		default:
			v.order(in.URI, in.Payload, say)
		}
	}
}

func (v *TV) register(payload map[string]any, say func(string, string, any)) bool {
	key, _ := payload["client-key"].(string)
	manifest, _ := payload["manifest"].(map[string]any)
	v.mu.Lock()
	known, starting, answer := v.Keys[key], v.Starting > 0, v.Answer
	if starting {
		v.Starting--
	}
	v.mu.Unlock()
	if manifest == nil || payload["pairingType"] != "PROMPT" {
		v.t.Errorf("a registration without manifest or prompt: %v", payload)
	}
	if starting {
		say("error", "500 Application error", map[string]any{})
		return false
	}
	if known {
		say("registered", "", map[string]any{"client-key": key})
		return true
	}
	say("response", "", map[string]any{"pairingType": "PROMPT", "returnValue": true})
	switch answer {
	case "accept":
		v.mu.Lock()
		key := fmt.Sprintf("key-%d", len(v.Keys)+1)
		v.Keys[key] = true
		v.mu.Unlock()
		say("registered", "", map[string]any{"client-key": key})
		return true
	case "refuse":
		say("error", "403 User denied access", "")
	}
	return false
}

func (v *TV) order(uri string, payload map[string]any, say func(string, string, any)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	ok := func(more map[string]any) {
		if more == nil {
			more = map[string]any{}
		}
		more["returnValue"] = true
		say("response", "", more)
	}
	switch uri {
	case "ssap://com.webos.service.tvpower/power/getPowerState":
		if v.NoState {
			say("error", "401 insufficient permissions", map[string]any{})
			return
		}
		state := map[string]any{"state": v.Power}
		if v.Processing != "" {
			state["processing"] = v.Processing
		}
		ok(state)
	case "ssap://com.webos.applicationManager/getForegroundAppInfo":
		app := v.App
		if v.Power != "Active" {
			app = ""
		}
		ok(map[string]any{"appId": app, "windowId": "", "processId": ""})
	case "ssap://system/getSystemInfo":
		ok(map[string]any{"features": map[string]any{"dvr": true}, "receiverType": "dvb", "modelName": "OLED55C1\x1b[31m"})
	case "ssap://com.webos.service.connectionmanager/getinfo":
		ok(map[string]any{
			"wiredInfo": map[string]any{"macAddress": WiredMAC}, "wifiInfo": map[string]any{"macAddress": WifiMAC}, "p2pInfo": map[string]any{"macAddress": "aa:bb:cc:00:00:03"},
		})
	case "ssap://system/turnOff":
		if v.Power != "Active" { // the trap: an off order to a TV that is off turns it on
			v.Power = "Active"
		} else if !v.StaysOn {
			v.Power = "Active Standby"
			if v.Deep {
				ok(nil)
				go v.Leave()
				return
			}
		}
		ok(nil)
	case "ssap://tv/getExternalInputList":
		ok(map[string]any{"devices": []map[string]any{
			{"id": "HDMI_1", "label": "Fodbold", "port": 1, "connected": true, "appId": "com.webos.app.hdmi1", "icon": "http://127.0.0.1/icon.png"},
			{"id": "HDMI_2", "label": "HDMI 2", "port": 2, "connected": true, "appId": "com.webos.app.hdmi2"},
			{"id": "HDMI_3", "label": "", "port": 3, "connected": false, "appId": "com.webos.app.hdmi3"},
		}})
	case "ssap://tv/switchInput":
		for i, id := range []string{"HDMI_1", "HDMI_2", "HDMI_3"} {
			if payload["inputId"] == id {
				v.App = fmt.Sprintf("com.webos.app.hdmi%d", i+1)
				ok(nil)
				return
			}
		}
		say("response", "", map[string]any{"returnValue": false, "errorCode": -1, "errorText": "no such input"})
	case "ssap://audio/getVolume":
		if v.OldVolume {
			ok(map[string]any{"volume": v.Volume, "muted": v.Muted, "scenario": "mastervolume_tv_speaker"})
		} else {
			ok(map[string]any{"volumeStatus": map[string]any{"volume": v.Volume, "muteStatus": v.Muted, "maxVolume": 100}, "callerId": "secondscreen.client"})
		}
	case "ssap://audio/setVolume":
		v.Volume = int(payload["volume"].(float64))
		ok(nil)
	case "ssap://audio/volumeUp":
		v.Volume++
		ok(nil)
	case "ssap://audio/volumeDown":
		v.Volume--
		ok(nil)
	case "ssap://audio/setMute":
		v.Muted = payload["mute"].(bool)
		ok(nil)
	default:
		say("error", "404 no such service or method", map[string]any{})
	}
}

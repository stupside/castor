package dlna

import (
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/stupside/castor/e2e/receiver"
)

// upnp is the device's UPnP side: its description, ConnectionManager and AVTransport.
type upnp struct {
	session            *receiver.Session
	sink, manufacturer string
	fetch              func(s *receiver.Session, uri, declared, features string)
	refusesPause       bool

	mu sync.Mutex
	// locked is how many more SetAVTransportURI the transport refuses.
	locked int
	// uri and meta are what SetAVTransportURI staged for Play.
	uri, meta string
	// reportedPlaying holds STOPPED back until castor has seen PLAYING, as a real transport does.
	reportedPlaying bool
}

// transportStates is AVTransport's word for each playback state.
var transportStates = map[receiver.Playback]string{
	receiver.Idle:    "NO_MEDIA_PRESENT",
	receiver.Playing: "PLAYING",
	receiver.Ended:   "STOPPED",
	receiver.Stopped: "STOPPED",
	receiver.Starved: "STOPPED",
}

func (u *upnp) description(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	fmt.Fprintf(w, `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>castor e2e</friendlyName>
    <manufacturer>%s</manufacturer>
    <UDN>uuid:castor-e2e</UDN>
    <serviceList>
      <service><serviceType>%s</serviceType><serviceId>urn:upnp-org:serviceId:ConnectionManager</serviceId><SCPDURL>/cm.xml</SCPDURL><controlURL>/control/cm</controlURL><eventSubURL>/event/cm</eventSubURL></service>
      <service><serviceType>%s</serviceType><serviceId>urn:upnp-org:serviceId:AVTransport</serviceId><SCPDURL>/avt.xml</SCPDURL><controlURL>/control/avt</controlURL><eventSubURL>/event/avt</eventSubURL></service>
    </serviceList>
  </device>
</root>`, html.EscapeString(u.manufacturer), connectionManager, avTransport)
}

// envelope is a SOAP request body, read by local name as a device's stack does.
type envelope struct {
	CurrentURI         string `xml:"Body>SetAVTransportURI>CurrentURI"`
	CurrentURIMetaData string `xml:"Body>SetAVTransportURI>CurrentURIMetaData"`
	SeekUnit           string `xml:"Body>Seek>Unit"`
	SeekTarget         string `xml:"Body>Seek>Target"`
}

const (
	invalidAction         = 401
	transitionUnavailable = 701
	transportLocked       = 705
	seekModeNotSupported  = 710
)

var faultDescriptions = map[int]string{
	invalidAction:         "Invalid Action",
	transitionUnavailable: "Transition not available",
	transportLocked:       "Transport is locked",
	seekModeNotSupported:  "Seek mode not supported",
}

// action returns the SOAP body or an AVTransport fault code.
func (u *upnp) action(name string, in envelope) (string, int) {
	switch name {
	case "GetProtocolInfo":
		return "<Source></Source><Sink>" + html.EscapeString(u.sink) + "</Sink>", 0
	case "SetAVTransportURI":
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.locked > 0 {
			u.locked--
			return "", transportLocked
		}
		u.uri, u.meta = in.CurrentURI, in.CurrentURIMetaData
	case "Play":
		u.play()
	case "Pause":
		if u.refusesPause {
			return "", invalidAction
		}
		if u.session.State() != receiver.Playing {
			u.session.Problem("Pause while %s", u.transportState())
		} else {
			u.session.Hold(true)
		}
	case "Stop":
		u.session.Stop()
	case "Seek":
		return "", u.seek(in.SeekUnit, in.SeekTarget)
	case "GetPositionInfo":
		played := u.session.Played().Round(time.Second)
		return fmt.Sprintf("<Track>1</Track><RelTime>%d:%02d:%02d</RelTime>",
			int(played.Hours()), int(played.Minutes())%60, int(played.Seconds())%60), 0
	case "GetMediaInfo":
		u.mu.Lock()
		defer u.mu.Unlock()
		return "<NrTracks>1</NrTracks><CurrentURI>" + html.EscapeString(u.uri) +
			"</CurrentURI><CurrentURIMetaData>" + html.EscapeString(u.meta) + "</CurrentURIMetaData>", 0
	case "GetTransportInfo":
		return "<CurrentTransportState>" + u.transportState() +
			"</CurrentTransportState><CurrentTransportStatus>OK</CurrentTransportStatus><CurrentSpeed>1</CurrentSpeed>", 0
	default:
		u.session.Problem("unexpected SOAP action %s", name)
		return "", invalidAction
	}
	return "", 0
}

// seek has the device ask for its stream from target, and is the fault it answers with where it cannot.
func (u *upnp) seek(unit, target string) int {
	at, ok := clockPosition(target)
	if unit != "REL_TIME" || !ok {
		u.session.Problem("Seek to %s %q, want REL_TIME H:MM:SS", unit, target)
		return seekModeNotSupported
	}
	if u.session.State() != receiver.Playing {
		return transitionUnavailable
	}
	if !u.session.Jump(at) {
		return seekModeNotSupported
	}
	return 0
}

func (u *upnp) play() {
	if u.session.Held() {
		u.session.Hold(false)
		return
	}

	u.mu.Lock()
	uri, meta := u.uri, u.meta
	u.mu.Unlock()
	if uri == "" {
		u.session.Problem("Play before SetAVTransportURI")
		return
	}

	for _, track := range didlCaptions(meta) {
		u.fetchCaption(track)
	}
	features := didlFeatures(meta)
	if timeSeeks(features) {
		u.session.TimeSeeks("TimeSeekRange.dlna.org", timeSeekRange)
	}
	u.fetch(u.session, uri, didlContentType(meta), features)
}

func (u *upnp) control(w http.ResponseWriter, req *http.Request) {
	service, name, ok := strings.Cut(strings.Trim(req.Header.Get("SOAPACTION"), `"`), "#")
	if !ok {
		http.Error(w, "no SOAPACTION", http.StatusBadRequest)
		return
	}

	var in envelope
	if err := xml.NewDecoder(req.Body).Decode(&in); err != nil {
		u.session.Problem("%s: undecodable SOAP body: %v", name, err)
		http.Error(w, "malformed SOAP body", http.StatusBadRequest)
		return
	}

	body, fault := u.action(name, in)

	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	if fault != 0 {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(
			w,
			`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode><errorDescription>%s</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`,
			fault, faultDescriptions[fault],
		)
		return
	}
	fmt.Fprintf(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%sResponse xmlns:u="%s">%s</u:%sResponse></s:Body></s:Envelope>`,
		name, service, body, name)
}

func (u *upnp) transportState() string {
	state := u.session.State()
	u.mu.Lock()
	defer u.mu.Unlock()
	if state.Over() && !u.reportedPlaying {
		state = receiver.Playing
	}
	u.reportedPlaying = u.reportedPlaying || state == receiver.Playing
	if state == receiver.Playing && u.session.Held() {
		return "PAUSED_PLAYBACK"
	}
	return transportStates[state]
}

// fetchCaption reads a text track the way a TV does and records it.
func (u *upnp) fetchCaption(url string) {
	req, err := http.NewRequestWithContext(u.session.Context(), http.MethodGet, url, nil)
	if err != nil {
		u.session.Problem("caption track %q: %v", url, err)
		return
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		u.session.Problem("caption track %q: %v", url, err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	u.session.Caption(string(body))
}

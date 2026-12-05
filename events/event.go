// Package events is the suite's one shape for an event on an estate's
// broker, and the receiver that takes events off it (Orchard decisions
// 1004 and 1008).
//
// Every event is a CloudEvents 1.0 event in its structured JSON form. The
// suite's own fields (actor, authority, cause, effects) ride twice: as
// extension attributes a broker's filter can match, with effects as one
// space-separated string, and whole under "suite" in the data, where a
// receiver reads them. An estate's own events, such as a cloud's change
// events, carry no suite fields and read the same way.
//
// An event is a hint, and its source is the truth. A Receiver hands an
// event on only through a Reread handler, which reads the thing the event
// names again before it acts, and stores each event once by its key.
package events

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
)

// SpecVersion is the CloudEvents version every event carries.
const SpecVersion = "1.0"

// ContentType is the media type of one event in structured mode.
const ContentType = "application/cloudevents+json; charset=utf-8"

// The limits an event is held to. They match the hub's own envelope.
const (
	MaxID      = 200
	MaxSource  = 500
	MaxType    = 200
	MaxSubject = 500
)

// The suite's extension attributes.
const (
	ExtActor     = "actor"
	ExtAuthority = "authority"
	ExtCause     = "cause"
	ExtEffects   = "effects"
)

// Suite is who made a change, under what authority, why, and what it
// changed.
type Suite struct {
	// Actor is who made it: person:<id>, agent:<id>, app:<client>, or system:<name>.
	Actor string `json:"actor"`
	// Authority is what let the actor make it, such as person:<id>, delegation:<n>, or proof.
	Authority string `json:"authority"`
	// Cause is what started it: a write's key, a proposal, or another event.
	Cause string `json:"cause"`
	// Effects are the addresses it changed.
	Effects []string `json:"effects"`
}

// Key names one event: the same id from the same source is the same event
// (CloudEvents 1.0, section 3.1.1).
type Key struct {
	Source string
	ID     string
}

func (k Key) String() string { return k.Source + "#" + k.ID }

// Event is one CloudEvents 1.0 event. Extensions hold every attribute the
// spec does not name, each a string, an integer, or a boolean.
type Event struct {
	ID              string
	Source          string
	Type            string
	Subject         string
	Time            time.Time
	DataContentType string
	DataSchema      string
	Data            json.RawMessage
	Extensions      map[string]any
}

// New makes an event a member sends: the suite's fields as extensions and
// under "suite" in its data, which must encode as a JSON object or be nil.
func New(id, source, typ, subject string, at time.Time, suite Suite, data any) (Event, error) {
	body := map[string]any{}
	if data != nil {
		raw, err := json.Marshal(data)
		if err != nil {
			return Event{}, fmt.Errorf("events: the data does not encode: %w", err)
		}
		if err := json.Unmarshal(raw, &body); err != nil || body == nil {
			return Event{}, errors.New("events: the data must be a JSON object, so the suite's fields can ride in it")
		}
	}
	if suite.Effects == nil {
		suite.Effects = []string{}
	}
	body["suite"] = suite
	raw, err := json.Marshal(body)
	if err != nil {
		return Event{}, fmt.Errorf("events: the data does not encode: %w", err)
	}
	e := Event{
		ID: id, Source: source, Type: typ, Subject: subject, Time: at.UTC(),
		DataContentType: "application/json",
		Data:            raw,
		Extensions: map[string]any{
			ExtActor:     suite.Actor,
			ExtAuthority: suite.Authority,
			ExtCause:     suite.Cause,
			ExtEffects:   strings.Join(suite.Effects, " "),
		},
	}
	return e, e.Validate()
}

// Key is the event's key, the one a receiver stores it once by.
func (e Event) Key() Key { return Key{Source: e.Source, ID: e.ID} }

// Suite reads the suite's fields from the data, and says false when the
// event carries none, as an estate's own events do.
func (e Event) Suite() (Suite, bool) {
	var d struct {
		Suite *Suite `json:"suite"`
	}
	if len(e.Data) == 0 || json.Unmarshal(e.Data, &d) != nil || d.Suite == nil {
		return Suite{}, false
	}
	return *d.Suite, true
}

// Decode reads the event's data into v.
func (e Event) Decode(v any) error {
	if len(e.Data) == 0 {
		return errors.New("events: the event carries no data")
	}
	return json.Unmarshal(e.Data, v)
}

// Extension reads one extension attribute as a string, the form a broker's
// filter matches.
func (e Event) Extension(name string) string {
	switch v := e.Extensions[name].(type) {
	case nil:
		return ""
	case string:
		return v
	default:
		return fmt.Sprint(v)
	}
}

var extensionName = regexp.MustCompile(`^[a-z0-9]{1,20}$`)

// core names the attributes the spec defines, which are never extensions.
var core = map[string]bool{
	"specversion": true, "id": true, "source": true, "type": true, "subject": true, "time": true,
	"datacontenttype": true, "dataschema": true, "data": true, "data_base64": true,
}

// Validate checks the event against CloudEvents 1.0 and the suite's
// limits, in words a sender can fix.
func (e Event) Validate() error {
	switch {
	case e.ID == "" || len(e.ID) > MaxID:
		return fmt.Errorf("events: id must be 1 to %d characters", MaxID)
	case e.Source == "" || len(e.Source) > MaxSource:
		return fmt.Errorf("events: source must be 1 to %d characters", MaxSource)
	case e.Type == "" || len(e.Type) > MaxType:
		return fmt.Errorf("events: type must be 1 to %d characters", MaxType)
	case len(e.Subject) > MaxSubject:
		return fmt.Errorf("events: subject must be at most %d characters", MaxSubject)
	}
	if e.DataContentType != "" && !strings.Contains(strings.ToLower(e.DataContentType), "json") {
		return fmt.Errorf("events: the data must be JSON, not %s", e.DataContentType)
	}
	if len(e.Data) > 0 && !json.Valid(e.Data) {
		return errors.New("events: the data is not valid JSON")
	}
	for _, name := range slices.Sorted(maps.Keys(e.Extensions)) {
		if core[name] || !extensionName.MatchString(name) {
			return fmt.Errorf("events: the extension %q is not 1 to 20 lower-case letters and digits, or is a core attribute", name)
		}
		switch e.Extensions[name].(type) {
		case string, bool, int, int32, int64:
		case float64:
			if f := e.Extensions[name].(float64); f != float64(int64(f)) {
				return fmt.Errorf("events: the extension %q is a number that is not an integer", name)
			}
		default:
			return fmt.Errorf("events: the extension %q must be a string, an integer, or a boolean", name)
		}
	}
	return nil
}

// MarshalJSON writes the event in the structured JSON form.
func (e Event) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, 9+len(e.Extensions))
	for k, v := range e.Extensions {
		m[k] = v
	}
	m["specversion"] = SpecVersion
	m["id"] = e.ID
	m["source"] = e.Source
	m["type"] = e.Type
	if e.Subject != "" {
		m["subject"] = e.Subject
	}
	if !e.Time.IsZero() {
		m["time"] = e.Time.Format(time.RFC3339Nano)
	}
	if e.DataContentType != "" {
		m["datacontenttype"] = e.DataContentType
	}
	if e.DataSchema != "" {
		m["dataschema"] = e.DataSchema
	}
	if len(e.Data) > 0 {
		m["data"] = e.Data
	}
	return json.Marshal(m)
}

// Parse reads one event in the structured JSON form, and checks it.
func Parse(b []byte) (Event, error) {
	var e Event
	if err := json.Unmarshal(b, &e); err != nil {
		return Event{}, err
	}
	return e, e.Validate()
}

// UnmarshalJSON reads the structured JSON form. Use Parse, which also
// checks the event.
func (e *Event) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]json.RawMessage
	if err := dec.Decode(&m); err != nil {
		return fmt.Errorf("events: not a CloudEvents %s event in structured JSON: %w", SpecVersion, err)
	}
	str := func(name string, required bool) (string, error) {
		raw, ok := m[name]
		if !ok {
			if required {
				return "", fmt.Errorf("events: not a CloudEvents %s event: %s is missing", SpecVersion, name)
			}
			return "", nil
		}
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return "", fmt.Errorf("events: %s must be a string", name)
		}
		return s, nil
	}
	spec, err := str("specversion", true)
	if err != nil {
		return err
	}
	if spec != SpecVersion {
		return fmt.Errorf("events: specversion is %q, not %q", spec, SpecVersion)
	}
	if _, ok := m["data_base64"]; ok {
		return errors.New("events: the event's data must be JSON, not data_base64")
	}
	out := Event{Extensions: map[string]any{}}
	for name, dst := range map[string]*string{"id": &out.ID, "source": &out.Source, "type": &out.Type} {
		if *dst, err = str(name, true); err != nil {
			return err
		}
	}
	for name, dst := range map[string]*string{"subject": &out.Subject, "datacontenttype": &out.DataContentType, "dataschema": &out.DataSchema} {
		if *dst, err = str(name, false); err != nil {
			return err
		}
	}
	at, err := str("time", false)
	if err != nil {
		return err
	}
	if at != "" {
		if out.Time, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return fmt.Errorf("events: time %q is not RFC 3339", at)
		}
	}
	if raw, ok := m["data"]; ok && !bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		out.Data = raw
	}
	for name, raw := range m {
		if core[name] {
			continue
		}
		var v any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if err := d.Decode(&v); err != nil {
			return err
		}
		if n, ok := v.(json.Number); ok {
			i, err := n.Int64()
			if err != nil {
				return fmt.Errorf("events: the extension %q is a number that is not an integer", name)
			}
			v = i
		}
		out.Extensions[name] = v
	}
	*e = out
	return nil
}

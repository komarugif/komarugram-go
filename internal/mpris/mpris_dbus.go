// SPDX-License-Identifier: Unlicense OR MIT

//go:build (linux && !android) || freebsd

package mpris

import (
	"fmt"
	"log"
	"math"
	"os"
	"reflect"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"

	"komarugram/internal/crash"
)

const (
	objectPath  = dbus.ObjectPath("/org/mpris/MediaPlayer2")
	rootIface   = "org.mpris.MediaPlayer2"
	playerIface = rootIface + ".Player"
	propsIface  = "org.freedesktop.DBus.Properties"
	// noTrack is the spec's track ID of no track.
	noTrack = dbus.ObjectPath("/org/mpris/MediaPlayer2/TrackList/NoTrack")
)

// tick is how often the State is asked for while something is shown: what
// plays changes on its own (a track ends, the next starts) and by the
// windows' buttons, which do not tell the player.
const tick = 500 * time.Millisecond

// Service is the player on the bus.
type Service struct {
	conn   *dbus.Conn
	opts   Options
	player Player

	poke     chan struct{}
	commands chan func(State) (Command, bool)
	done     chan struct{}
	close    sync.Once

	mu sync.Mutex
	// state is the State shown, at, when it was asked; props are its
	// properties, by interface.
	state State
	at    time.Time
	props map[string]map[string]dbus.Variant
	// name is the bus name owned while something is shown, "" otherwise.
	name string
	// retell are the properties a client wrote, to tell again whatever
	// came of the write.
	retell map[string]bool
}

// Start puts the player on the session bus. It shows nothing until Changed
// finds something playing; it fails without a session bus.
func Start(opts Options, player Player) (*Service, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("mpris: %w", err)
	}
	s := &Service{
		conn: conn, opts: opts, player: player,
		poke:     make(chan struct{}, 1),
		commands: make(chan func(State) (Command, bool), 16),
		done:     make(chan struct{}),
		props:    properties(State{}, opts),
		retell:   map[string]bool{},
	}
	if err := s.export(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("mpris: %w", err)
	}
	go s.run()
	s.Changed()
	return s, nil
}

// Changed asks the State again soon: something started, stopped or
// changed. Any goroutine may call it; it does not wait.
func (s *Service) Changed() {
	if s == nil {
		return
	}
	select {
	case s.poke <- struct{}{}:
	default:
	}
}

// Close takes the player off the bus.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.close.Do(func() {
		close(s.done)
		s.conn.Close()
	})
}

// run asks the State, and does the commands, on a goroutine of its own:
// one at a time, in the order they came.
func (s *Service) run() {
	defer crash.Recover("mpris", nil)
	timer := time.NewTimer(tick)
	defer timer.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-s.poke:
		case <-timer.C:
		case resolve := <-s.commands:
			if c, ok := resolve(s.ask()); ok {
				s.do(c)
			}
		}
		active := s.update()
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		if active {
			timer.Reset(tick)
		}
	}
}

// ask is the player's State; a panic there is nothing playing.
func (s *Service) ask() (st State) {
	defer crash.Recover("mpris state", func(*crash.Panic) { st = State{} })
	return s.player.State()
}

// do hands c to the player.
func (s *Service) do(c Command) {
	defer crash.Recover("mpris command", nil)
	s.player.Do(c)
}

// update shows the State: the player takes its name on the bus when
// something plays and gives it up when nothing does, and tells what
// changed meanwhile. It reports whether something is shown.
func (s *Service) update() bool {
	st := s.ask()
	now := time.Now()
	s.mu.Lock()
	prev, prevAt, name := s.state, s.at, s.name
	old := s.props
	s.state, s.at = st, now
	s.props = properties(st, s.opts)
	props := s.props
	retell := s.retell
	s.retell = map[string]bool{}
	s.mu.Unlock()
	if st.Status == None {
		if name != "" {
			if _, err := s.conn.ReleaseName(name); err != nil {
				log.Printf("mpris: %v", err)
			}
			s.setName("")
		}
		return false
	}
	if name == "" {
		// A new player: the desktop reads all of it.
		if name = s.request(); name == "" {
			return true
		}
		s.setName(name)
		return true
	}
	for _, iface := range []string{rootIface, playerIface} {
		changed := changedProperties(old[iface], props[iface])
		if iface == playerIface {
			for name := range retell {
				changed[name] = props[iface][name]
			}
		}
		if len(changed) > 0 {
			s.emit(propsIface+".PropertiesChanged", iface, changed, []string{})
		}
	}
	if seeked(prev, st, now.Sub(prevAt)) {
		s.emit(playerIface+".Seeked", micro(st.Position))
	}
	return true
}

func (s *Service) setName(name string) {
	s.mu.Lock()
	s.name = name
	s.mu.Unlock()
}

// request takes the player's bus name, or the one of another instance
// when an instance has it; "" when it can take neither.
func (s *Service) request() string {
	base := "org.mpris.MediaPlayer2." + s.opts.Name
	for _, name := range []string{base, fmt.Sprintf("%s.instance%d", base, os.Getpid())} {
		reply, err := s.conn.RequestName(name, dbus.NameFlagDoNotQueue)
		if err != nil {
			log.Printf("mpris: %v", err)
			return ""
		}
		if reply == dbus.RequestNameReplyPrimaryOwner || reply == dbus.RequestNameReplyAlreadyOwner {
			return name
		}
	}
	return ""
}

func (s *Service) emit(name string, values ...any) {
	if err := s.conn.Emit(objectPath, name, values...); err != nil {
		log.Printf("mpris: %v", err)
	}
}

// command queues what the desktop asked, worked out from the State when
// its turn comes; a burst past the queue is dropped.
func (s *Service) command(resolve func(State) (Command, bool)) *dbus.Error {
	select {
	case s.commands <- resolve:
	default:
	}
	return nil
}

func (s *Service) simple(kind CommandKind) func() *dbus.Error {
	return func() *dbus.Error {
		return s.command(func(st State) (Command, bool) { return Command{Kind: kind}, st.Status != None })
	}
}

// export publishes the player. Its methods are tables of functions: godbus's
// Export looks methods up by reflection, which keeps the linker from
// dropping any exported method in the program (see internal/tray).
func (s *Service) export() error {
	if err := s.conn.ExportMethodTable(map[string]any{
		"Raise": s.simple(Raise),
		"Quit":  func() *dbus.Error { return nil },
	}, objectPath, rootIface); err != nil {
		return err
	}
	if err := s.conn.ExportMethodTable(map[string]any{
		"Next":      s.simple(Next),
		"Previous":  s.simple(Previous),
		"Pause":     s.simple(Pause),
		"PlayPause": s.simple(PlayPause),
		"Stop":      s.simple(Stop),
		"Play":      s.simple(Play),
		"Seek": func(offset int64) *dbus.Error {
			return s.command(func(st State) (Command, bool) { return seek(st, offset) })
		},
		"SetPosition": func(track dbus.ObjectPath, position int64) *dbus.Error {
			return s.command(func(st State) (Command, bool) { return setPosition(st, track, position) })
		},
		"OpenUri": func(string) *dbus.Error {
			return dbus.NewError("org.freedesktop.DBus.Error.NotSupported", []any{"no URIs are opened"})
		},
	}, objectPath, playerIface); err != nil {
		return err
	}
	if err := s.conn.ExportMethodTable(map[string]any{
		"Get":    s.get,
		"GetAll": s.getAll,
		"Set":    s.set,
	}, objectPath, propsIface); err != nil {
		return err
	}
	return s.conn.ExportMethodTable(map[string]any{
		"Introspect": func() (string, *dbus.Error) { return introspection, nil },
	}, objectPath, "org.freedesktop.DBus.Introspectable")
}

func unknownProperty(iface, name string) *dbus.Error {
	return dbus.NewError("org.freedesktop.DBus.Error.UnknownProperty", []any{"no property " + iface + "." + name})
}

func (s *Service) get(iface, name string) (dbus.Variant, *dbus.Error) {
	if iface == playerIface && name == "Position" {
		return dbus.MakeVariant(micro(s.position())), nil
	}
	s.mu.Lock()
	v, ok := s.props[iface][name]
	s.mu.Unlock()
	if !ok {
		return dbus.Variant{}, unknownProperty(iface, name)
	}
	return v, nil
}

func (s *Service) getAll(iface string) (map[string]dbus.Variant, *dbus.Error) {
	s.mu.Lock()
	props := s.props[iface]
	s.mu.Unlock()
	out := make(map[string]dbus.Variant, len(props)+1)
	for k, v := range props {
		out[k] = v
	}
	if iface == playerIface {
		out["Position"] = dbus.MakeVariant(micro(s.position()))
	}
	return out, nil
}

// position is where the track shown is now: where it was when the State
// was asked, and as far on as it played since, so that the bus never waits
// on the player.
func (s *Service) position() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return extrapolate(s.state, time.Since(s.at))
}

func (s *Service) set(iface, name string, v dbus.Variant) *dbus.Error {
	if iface == playerIface {
		var resolve func(State) (Command, bool)
		switch name {
		case "Rate":
			value, _ := v.Value().(float64)
			resolve = func(st State) (Command, bool) { return setRate(st, value) }
		case "Volume":
			value, _ := v.Value().(float64)
			resolve = func(st State) (Command, bool) { return setVolume(st, value) }
		case "LoopStatus":
			value, _ := v.Value().(string)
			resolve = func(st State) (Command, bool) { return setLoop(st, value) }
		case "Shuffle":
			value, _ := v.Value().(bool)
			resolve = func(st State) (Command, bool) { return setShuffle(st, value) }
		}
		if resolve != nil {
			// The value the client wrote is told again after, whether
			// the player took it or not: a client shows what it wrote
			// until told otherwise.
			s.mu.Lock()
			s.retell[name] = true
			s.mu.Unlock()
			return s.command(resolve)
		}
	}
	if _, err := s.get(iface, name); err != nil {
		return err
	}
	return dbus.NewError("org.freedesktop.DBus.Error.PropertyReadOnly", []any{iface + "." + name + " is read-only"})
}

// micro is d in the microseconds of the spec.
func micro(d time.Duration) int64 { return d.Microseconds() }

// trackPath is the object path of track, the spec's mpris:trackid.
func trackPath(track uint64) dbus.ObjectPath {
	if track == 0 {
		return noTrack
	}
	return dbus.ObjectPath(fmt.Sprintf("/komarugram/track/%d", track))
}

func loopName(l Loop) string {
	switch l {
	case LoopTrack:
		return "Track"
	case LoopPlaylist:
		return "Playlist"
	}
	return "None"
}

// loopOf is the Loop of a LoopStatus; false for none of the spec's.
func loopOf(name string) (Loop, bool) {
	switch name {
	case "None":
		return LoopNone, true
	case "Track":
		return LoopTrack, true
	case "Playlist":
		return LoopPlaylist, true
	}
	return 0, false
}

func statusName(s Status) string {
	switch s {
	case Playing:
		return "Playing"
	case Paused:
		return "Paused"
	}
	return "Stopped"
}

// metadata is the track's Metadata: its ID, and what is known of it.
func metadata(st State) map[string]dbus.Variant {
	m := map[string]dbus.Variant{"mpris:trackid": dbus.MakeVariant(trackPath(st.Track))}
	if st.Length > 0 {
		m["mpris:length"] = dbus.MakeVariant(micro(st.Length))
	}
	if st.Title != "" {
		m["xesam:title"] = dbus.MakeVariant(st.Title)
	}
	if st.Artist != "" {
		m["xesam:artist"] = dbus.MakeVariant([]string{st.Artist})
	}
	if st.Album != "" {
		m["xesam:album"] = dbus.MakeVariant(st.Album)
	}
	if st.ArtURL != "" {
		m["mpris:artUrl"] = dbus.MakeVariant(st.ArtURL)
	}
	return m
}

// properties are the properties of st, by interface, but Position, which
// is worked out when it is read.
func properties(st State, opts Options) map[string]map[string]dbus.Variant {
	some := st.Status != None
	rate, minRate, maxRate := st.Rate, st.MinRate, st.MaxRate
	if rate <= 0 {
		rate = 1
	}
	minRate, maxRate = min(minRate, rate), max(maxRate, rate)
	if minRate <= 0 {
		minRate = rate
	}
	return map[string]map[string]dbus.Variant{
		rootIface: {
			"CanQuit":             dbus.MakeVariant(false),
			"CanRaise":            dbus.MakeVariant(opts.CanRaise),
			"Fullscreen":          dbus.MakeVariant(false),
			"CanSetFullscreen":    dbus.MakeVariant(false),
			"HasTrackList":        dbus.MakeVariant(false),
			"Identity":            dbus.MakeVariant(opts.Identity),
			"DesktopEntry":        dbus.MakeVariant(opts.DesktopEntry),
			"SupportedUriSchemes": dbus.MakeVariant([]string{}),
			"SupportedMimeTypes":  dbus.MakeVariant([]string{}),
		},
		playerIface: {
			"PlaybackStatus": dbus.MakeVariant(statusName(st.Status)),
			"Rate":           dbus.MakeVariant(rate),
			"MinimumRate":    dbus.MakeVariant(minRate),
			"MaximumRate":    dbus.MakeVariant(maxRate),
			"Metadata":       dbus.MakeVariant(metadata(st)),
			"Volume":         dbus.MakeVariant(st.Volume),
			"CanGoNext":      dbus.MakeVariant(some && st.CanNext),
			"CanGoPrevious":  dbus.MakeVariant(some && st.CanPrevious),
			"CanPlay":        dbus.MakeVariant(some),
			"CanPause":       dbus.MakeVariant(some),
			"CanSeek":        dbus.MakeVariant(some && st.CanSeek && st.Length > 0),
			"CanControl":     dbus.MakeVariant(true),
			"LoopStatus":     dbus.MakeVariant(loopName(st.Loop)),
			"Shuffle":        dbus.MakeVariant(st.Shuffle),
		},
	}
}

// changedProperties are the properties of now that old has not, or has
// with another value.
func changedProperties(old, now map[string]dbus.Variant) map[string]dbus.Variant {
	changed := map[string]dbus.Variant{}
	for k, v := range now {
		if o, ok := old[k]; !ok || !reflect.DeepEqual(o.Value(), v.Value()) {
			changed[k] = v
		}
	}
	return changed
}

// extrapolate is where st's track is after since: as far on as it plays
// in that time while it plays, and no farther than its end.
func extrapolate(st State, since time.Duration) time.Duration {
	pos := st.Position
	if st.Status == Playing {
		rate := st.Rate
		if rate <= 0 {
			rate = 1
		}
		pos += time.Duration(float64(since) * rate)
	}
	if st.Length > 0 {
		pos = min(pos, st.Length)
	}
	return max(pos, 0)
}

// seekTolerance is how far a track may be from where it should have
// played to before that counts as a move through it: the State is asked
// on a timer, which is late by the scheduler's whims.
const seekTolerance = time.Second

// seeked reports whether the desktop is to be told of a jump in the track
// from prev, since before, to now: another track started, or the track
// was moved through, by the desktop or in a window.
func seeked(prev, now State, since time.Duration) bool {
	if now.Status == None {
		return false
	}
	if prev.Track != now.Track {
		return true
	}
	d := now.Position - extrapolate(prev, since)
	return d > seekTolerance || d < -seekTolerance
}

// seek is the spec's Seek by offset microseconds from where st is: a move
// past the end is to the next track, and one before the start, to it.
func seek(st State, offset int64) (Command, bool) {
	if st.Status == None || !st.CanSeek || st.Length <= 0 {
		return Command{}, false
	}
	pos := st.Position + time.Duration(offset)*time.Microsecond
	if pos > st.Length {
		if st.CanNext {
			return Command{Kind: Next}, true
		}
		return Command{}, false
	}
	return Command{Kind: SetPosition, Position: max(pos, 0)}, true
}

// setPosition is the spec's SetPosition: ignored for another track than
// st's, or a position outside it.
func setPosition(st State, track dbus.ObjectPath, position int64) (Command, bool) {
	pos := time.Duration(position) * time.Microsecond
	if st.Status == None || !st.CanSeek || track != trackPath(st.Track) || pos < 0 || pos > st.Length {
		return Command{}, false
	}
	return Command{Kind: SetPosition, Position: pos}, true
}

// setRate is a write of Rate: 0 pauses, as the spec has it, and a rate
// outside MinimumRate to MaximumRate is ignored.
func setRate(st State, rate float64) (Command, bool) {
	switch {
	case st.Status == None || math.IsNaN(rate):
		return Command{}, false
	case rate == 0:
		return Command{Kind: Pause}, true
	case rate < st.MinRate || rate > st.MaxRate || rate == st.Rate:
		return Command{}, false
	}
	return Command{Kind: SetRate, Value: rate}, true
}

// setLoop is a write of LoopStatus, which the player may not take.
func setLoop(st State, name string) (Command, bool) {
	loop, ok := loopOf(name)
	if st.Status == None || !st.CanOrder || !ok || loop == st.Loop {
		return Command{}, false
	}
	return Command{Kind: SetLoop, Loop: loop}, true
}

// setShuffle is a write of Shuffle, which the player may not take.
func setShuffle(st State, shuffle bool) (Command, bool) {
	if st.Status == None || !st.CanOrder || shuffle == st.Shuffle {
		return Command{}, false
	}
	return Command{Kind: SetShuffle, Shuffle: shuffle}, true
}

// setVolume is a write of Volume, held within 0 to 1.
func setVolume(st State, volume float64) (Command, bool) {
	if st.Status == None || math.IsNaN(volume) {
		return Command{}, false
	}
	return Command{Kind: SetVolume, Value: min(max(volume, 0), 1)}, true
}

const introspection = `<node>
 <interface name="org.mpris.MediaPlayer2">
  <method name="Raise"/>
  <method name="Quit"/>
  <property name="CanQuit" type="b" access="read"/>
  <property name="Fullscreen" type="b" access="read"/>
  <property name="CanSetFullscreen" type="b" access="read"/>
  <property name="CanRaise" type="b" access="read"/>
  <property name="HasTrackList" type="b" access="read"/>
  <property name="Identity" type="s" access="read"/>
  <property name="DesktopEntry" type="s" access="read"/>
  <property name="SupportedUriSchemes" type="as" access="read"/>
  <property name="SupportedMimeTypes" type="as" access="read"/>
 </interface>
 <interface name="org.mpris.MediaPlayer2.Player">
  <method name="Next"/>
  <method name="Previous"/>
  <method name="Pause"/>
  <method name="PlayPause"/>
  <method name="Stop"/>
  <method name="Play"/>
  <method name="Seek"><arg direction="in" type="x" name="Offset"/></method>
  <method name="SetPosition"><arg direction="in" type="o" name="TrackId"/><arg direction="in" type="x" name="Position"/></method>
  <method name="OpenUri"><arg direction="in" type="s" name="Uri"/></method>
  <signal name="Seeked"><arg name="Position" type="x"/></signal>
  <property name="PlaybackStatus" type="s" access="read"/>
  <property name="Rate" type="d" access="readwrite"/>
  <property name="LoopStatus" type="s" access="readwrite"/>
  <property name="Shuffle" type="b" access="readwrite"/>
  <property name="Metadata" type="a{sv}" access="read"/>
  <property name="Volume" type="d" access="readwrite"/>
  <property name="Position" type="x" access="read">
   <annotation name="org.freedesktop.DBus.Property.EmitsChangedSignal" value="false"/>
  </property>
  <property name="MinimumRate" type="d" access="read"/>
  <property name="MaximumRate" type="d" access="read"/>
  <property name="CanGoNext" type="b" access="read"/>
  <property name="CanGoPrevious" type="b" access="read"/>
  <property name="CanPlay" type="b" access="read"/>
  <property name="CanPause" type="b" access="read"/>
  <property name="CanSeek" type="b" access="read"/>
  <property name="CanControl" type="b" access="read">
   <annotation name="org.freedesktop.DBus.Property.EmitsChangedSignal" value="false"/>
  </property>
 </interface>
 <interface name="org.freedesktop.DBus.Properties">
  <method name="Get"><arg direction="in" type="s" name="interface"/><arg direction="in" type="s" name="name"/><arg direction="out" type="v" name="value"/></method>
  <method name="GetAll"><arg direction="in" type="s" name="interface"/><arg direction="out" type="a{sv}" name="properties"/></method>
  <method name="Set"><arg direction="in" type="s" name="interface"/><arg direction="in" type="s" name="name"/><arg direction="in" type="v" name="value"/></method>
  <signal name="PropertiesChanged"><arg type="s" name="interface"/><arg type="a{sv}" name="changed"/><arg type="as" name="invalidated"/></signal>
 </interface>
 <interface name="org.freedesktop.DBus.Introspectable">
  <method name="Introspect"><arg direction="out" type="s" name="xml"/></method>
 </interface>
</node>`

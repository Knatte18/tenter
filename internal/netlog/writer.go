// writer.go writes the log, and decides which requests get a line and which are only counted.

package netlog

import (
	"bytes"
	"cmp"
	"encoding/json"
	"os"
	"slices"
	"sync"
	"time"
)

// LongestFile is how many bytes the file of a day holds before the rest of the day is only counted.
const LongestFile = 50_000_000

const (
	// mostRefused and mostOthers are how many different lines one tent gets in a minute, of refusals and of all else.
	mostRefused = 100
	mostOthers  = 1000
	// longestText is how many signs a text that a tent chose can have in a line.
	longestText = 200
	// daysKept is how many days old a file can be.
	daysKept = 30
	// lookPause is the time between two looks at whether the minute is over.
	lookPause = time.Second
)

// Folder is the folder that the log lies in. Its methods are called by one goroutine at a time.
type Folder interface {
	// OpenToAdd opens the file called name for reading it and adding to it, and makes it when it is missing.
	// It gives an error for anything but an ordinary file.
	OpenToAdd(name string) (*os.File, error)
	// RemoveWhere removes each file whose name isUnwanted holds for.
	RemoveWhere(isUnwanted func(name string) bool) error
}

// Writer writes the log of one camp. Writers are made by NewWriter, and are safe for use by several goroutines at once.
type Writer struct {
	folder      Folder
	report      func(text string)
	longestFile int64
	stopping    chan struct{}
	looking     sync.WaitGroup

	mutex sync.Mutex
	// minute is the one that the counts are for, in UTC. Its day says which file is written.
	minute time.Time
	// active holds the tents that have asked for something in the minute, in the order they first did.
	active []*Tent
	// unwritten counts the requests that no line tells about yet, by outcome.
	unwritten map[Outcome]int
	// lastFault is the last reported reason why the log could not be written, and empty when it can be.
	lastFault string
}

// Tent writes what one tent asks for. It is safe for use by several goroutines at once.
type Tent struct {
	log          *Writer
	name, folder string
	// asked is nil when the tent has asked for nothing in the minute.
	asked *askedInMinute
}

// askedInMinute is what one tent has asked for in one minute.
type askedInMinute struct {
	// repeated holds each request that has a line, and how many more there were like it.
	repeated map[Request]int
	// refused and others count the lines.
	refused, others int
	// beyond counts the requests that got no line, by outcome.
	beyond map[Outcome]int
}

// NewWriter returns a writer that keeps the log in folder, and removes the files there that are too old.
// The file of a day is full at longestFile bytes. report is called with each new reason why the log cannot be written.
func NewWriter(folder Folder, report func(text string), longestFile int64) *Writer {
	w := &Writer{folder: folder, report: report, longestFile: longestFile, stopping: make(chan struct{}),
		minute: time.Now().UTC().Truncate(time.Minute), unwritten: map[Outcome]int{}}
	w.removeOld()
	w.looking.Go(w.watchMinutes)
	return w
}

// Tent returns what writes the requests of a tent whose program was started in folder.
// name is the one that the camp has given the tent.
func (w *Writer) Tent(name, folder string) *Tent {
	return &Tent{log: w, name: name, folder: OrdinaryText(folder, longestText)}
}

// Stop writes the counts that are left. It must be called once.
func (w *Writer) Stop() {
	close(w.stopping)
	w.looking.Wait()
	w.mutex.Lock()
	defer w.mutex.Unlock()
	now := time.Now().UTC()
	w.turnTo(now)
	w.writeCountsOfMinute(now)
	w.writeUnwritten(now, true)
}

// Add puts a request in the log, by a line or in a count.
func (tent *Tent) Add(request Request) {
	for _, text := range []*string{&request.Address, &request.Method, &request.Path} {
		*text = OrdinaryText(*text, longestText)
	}
	w := tent.log
	w.mutex.Lock()
	defer w.mutex.Unlock()
	now := time.Now().UTC()
	w.turnTo(now)
	if tent.asked == nil {
		tent.asked = &askedInMinute{repeated: map[Request]int{}, beyond: map[Outcome]int{}}
		w.active = append(w.active, tent)
	}
	if tent.asked.takes(request) {
		w.write(Line{Time: now, Folder: tent.folder, Tent: tent.name, Request: request})
	}
}

// takes counts request, and reports whether it gets a line of its own.
func (asked *askedInMinute) takes(request Request) bool {
	if count, hasLine := asked.repeated[request]; hasLine {
		asked.repeated[request] = count + 1
		return false
	}
	lines, most := &asked.others, mostOthers
	if request.Outcome.IsRefused() {
		lines, most = &asked.refused, mostRefused
	}
	if *lines == most {
		asked.beyond[request.Outcome]++
		return false
	}
	*lines++
	asked.repeated[request] = 0
	return true
}

// watchMinutes writes the counts of each minute soon after it is over, until the writer stops.
func (w *Writer) watchMinutes() {
	looks := time.NewTicker(lookPause)
	defer looks.Stop()
	for {
		select {
		case <-w.stopping:
			return
		case <-looks.C:
			w.mutex.Lock()
			w.turnTo(time.Now().UTC())
			w.mutex.Unlock()
		}
	}
}

// turnTo writes the counts of the minute before when now lies in another one, and of the day before in the same way.
// The caller must hold the mutex, as for every method below.
func (w *Writer) turnTo(now time.Time) {
	minute := now.Truncate(time.Minute)
	if minute.Equal(w.minute) {
		return
	}
	// The time of now can lie hours after the minute, such as when the machine has slept.
	w.writeCountsOfMinute(w.minute.Add(time.Minute))
	isNewDay := nameOf(minute) != nameOf(w.minute)
	w.writeUnwritten(now, isNewDay)
	w.minute = minute
	if isNewDay {
		w.removeOld()
	}
}

// writeCountsOfMinute writes what each tent has asked for beyond its lines, with the time given, and forgets the minute.
func (w *Writer) writeCountsOfMinute(at time.Time) {
	for _, tent := range w.active {
		var repeated []Line
		for request, count := range tent.asked.repeated {
			if count > 0 {
				repeated = append(repeated, Line{Time: at, Folder: tent.folder, Tent: tent.name, Request: request, Count: count})
			}
		}
		slices.SortFunc(repeated, func(a, b Line) int {
			return cmp.Or(cmp.Compare(a.Address, b.Address), cmp.Compare(a.Path, b.Path),
				cmp.Compare(a.Method, b.Method), cmp.Compare(a.Outcome, b.Outcome))
		})
		for _, line := range repeated {
			w.write(line)
		}
		if len(tent.asked.beyond) > 0 {
			w.write(Line{Time: at, Folder: tent.folder, Tent: tent.name, Counts: tent.asked.beyond})
		}
		tent.asked = nil
	}
	w.active = nil
}

// write adds a line to the file of the day, or counts what it tells when the file is full or cannot be written.
func (w *Writer) write(line Line) {
	w.writeUnwritten(line.Time, false)
	file, size, err := w.open()
	if err == nil {
		defer file.Close()
		if size < w.longestFile {
			size, err = appendLine(file, size, line)
			w.note(err)
			if err == nil {
				w.noteFull(file, size, line.Time)
				return
			}
		}
	}
	if line.Counts == nil {
		w.unwritten[line.Outcome] += max(1, line.Count)
	}
	for outcome, count := range line.Counts {
		w.unwritten[outcome] += count
	}
}

// writeUnwritten writes the counts of the requests that no line tells about, when there are any and the file takes them.
// A full file takes them only when alsoWhenFull is true.
func (w *Writer) writeUnwritten(now time.Time, alsoWhenFull bool) {
	if len(w.unwritten) == 0 {
		return
	}
	file, size, err := w.open()
	if err != nil {
		return
	}
	defer file.Close()
	isFull := size >= w.longestFile
	if isFull && !alsoWhenFull {
		return
	}
	size, err = appendLine(file, size, Line{Time: now, Counts: w.unwritten})
	w.note(err)
	if err != nil {
		return
	}
	w.unwritten = map[Outcome]int{}
	if !isFull {
		w.noteFull(file, size, now)
	}
}

// noteFull writes that the file is full when it has just become so, at size bytes.
func (w *Writer) noteFull(file *os.File, size int64, now time.Time) {
	if size >= w.longestFile {
		_, err := appendLine(file, size, Line{Time: now, IsFull: true})
		w.note(err)
	}
}

// open opens the file of the day for adding to it, and returns its size too.
func (w *Writer) open() (*os.File, int64, error) {
	// The file and its folder can have been replaced since the last time, so both are opened anew.
	file, err := w.folder.OpenToAdd(nameOf(w.minute))
	if err != nil {
		w.note(err)
		return nil, 0, err
	}
	info, err := file.Stat()
	if err != nil {
		w.note(err)
		file.Close()
		return nil, 0, err
	}
	return file, info.Size(), nil
}

// note reports a reason why the log cannot be written, once for as long as it stays the same. err is nil when it can.
func (w *Writer) note(err error) {
	fault := ""
	if err != nil {
		fault = "the network log cannot be written: " + err.Error()
	}
	if fault != "" && fault != w.lastFault {
		w.report(fault)
	}
	w.lastFault = fault
}

// removeOld removes the files of the log that are too old.
func (w *Writer) removeOld() {
	const hoursOfDay = 24 * time.Hour
	oldest := w.minute.Truncate(hoursOfDay).AddDate(0, 0, -daysKept)
	err := w.folder.RemoveWhere(func(name string) bool {
		day, isLog := dayOf(name)
		return isLog && day.Before(oldest)
	})
	if err != nil {
		w.report("old files of the network log cannot be removed: " + err.Error())
	}
}

// appendLine adds a line to file, which holds size bytes, and returns how many it holds then.
// The line never joins one before it that was cut off.
// A line that cannot be written whole is taken away again.
func appendLine(file *os.File, size int64, line Line) (int64, error) {
	isCut, err := endsInCutLine(file, size)
	if err != nil {
		return size, err
	}
	var text bytes.Buffer
	if isCut {
		text.WriteByte('\n')
	}
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(line); err != nil {
		return size, err
	}
	written, err := file.Write(text.Bytes())
	if err != nil {
		// When this fails too, a cut line is left, which harms no other line.
		_ = file.Truncate(size)
		return size, err
	}
	return size + int64(written), nil
}

// endsInCutLine reports whether the last line of file, which holds size bytes, has no end.
func endsInCutLine(file *os.File, size int64) (bool, error) {
	if size == 0 {
		return false, nil
	}
	last := make([]byte, 1)
	if _, err := file.ReadAt(last, size-1); err != nil {
		return false, err
	}
	return last[0] != '\n', nil
}

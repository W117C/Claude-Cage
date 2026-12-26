package workbench

// jobLogCap is how many trailing bytes of a job's output stay queryable.
const jobLogCap = 24000

// jobLog keeps the tail of a running job's output in a fixed buffer.
//
// Appending to a string log rebuilt the whole value on every line: once the
// log sat at its cap, a chatty job allocated a fresh 24 KB string per line for
// as long as it ran. This ring copies only the new bytes on write, and builds
// the string once, when a caller reads it.
type jobLog struct {
	buf   []byte
	start int
	size  int
	text  string
	stale bool
}

func (l *jobLog) reset() {
	l.start, l.size = 0, 0
	l.text, l.stale = "", false
}

// write appends p, dropping the oldest bytes past the cap.
func (l *jobLog) write(p []byte) {
	if len(p) == 0 {
		return
	}
	if l.buf == nil {
		l.buf = make([]byte, jobLogCap)
	}
	l.stale = true
	capacity := len(l.buf)
	if len(p) >= capacity {
		copy(l.buf, p[len(p)-capacity:])
		l.start, l.size = 0, capacity
		return
	}
	w := (l.start + l.size) % capacity
	n := copy(l.buf[w:], p)
	copy(l.buf, p[n:])
	l.size += len(p)
	if l.size > capacity {
		l.start = (l.start + l.size - capacity) % capacity
		l.size = capacity
	}
}

// String returns the retained bytes in order.
func (l *jobLog) String() string {
	if !l.stale {
		return l.text
	}
	l.stale = false
	if l.size == 0 {
		l.text = ""
		return l.text
	}
	b := make([]byte, l.size)
	n := copy(b, l.buf[l.start:])
	copy(b[n:], l.buf[:l.size-n])
	l.text = string(b)
	return l.text
}

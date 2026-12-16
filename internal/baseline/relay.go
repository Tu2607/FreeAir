package baseline

import (
	"errors"
	"net"
	"sync"
	"time"
)

type RelayConfig struct {
	BandwidthBPS uint64
	OneWayDelay  time.Duration
	QueueBytes   int
}

// Fault targets host-to-client UDP datagrams. Verify the affected video offsets in qlog.
type Fault struct {
	AfterHostBytes          uint64 // Skip this many host UDP payload bytes after arming.
	MinDropBytes            int    // Skip small ACK-only datagrams when targeting a picture.
	DropFinal, Blackout     bool
	BlackoutFor, StartAfter time.Duration
}

type RelayStats struct {
	ClientToHostDatagrams, HostToClientDatagrams, ClientToHostBytes, HostToClientBytes uint64
	DroppedDatagrams, QueueOverflows, WriteErrors                                      uint64
	DroppedPayloadOffset                                                               int64
	DroppedPayloadLength, PeakQueuedBytes                                              int
	FaultOnsetAt, DroppedAt, BlackoutReopenedAt                                        time.Time
}

type queuedPacket struct {
	payload []byte
	dst     *net.UDPAddr
	due     time.Time
}

// packetQueue provides an ordered FIFO bounded by payload bytes.
type packetQueue struct {
	mu           sync.Mutex
	ready        *sync.Cond
	packets      []queuedPacket
	bytes, limit int
	closed       bool
}

func newPacketQueue(limit int) *packetQueue {
	q := &packetQueue{limit: limit}
	q.ready = sync.NewCond(&q.mu)
	return q
}
func (q *packetQueue) push(p queuedPacket) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.bytes+len(p.payload) > q.limit {
		return false
	}
	q.packets = append(q.packets, p)
	q.bytes += len(p.payload)
	q.ready.Signal()
	return true
}
func (q *packetQueue) pop() (queuedPacket, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for len(q.packets) == 0 && !q.closed {
		q.ready.Wait()
	}
	if len(q.packets) == 0 {
		return queuedPacket{}, false
	}
	p := q.packets[0]
	copy(q.packets, q.packets[1:])
	q.packets[len(q.packets)-1] = queuedPacket{}
	q.packets = q.packets[:len(q.packets)-1]
	q.bytes -= len(p.payload)
	return p, true
}
func (q *packetQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.packets = nil
	q.bytes = 0
	q.ready.Broadcast()
	q.mu.Unlock()
}

// Relay uses one IPv4 socket so the client always sees a stable relay address.
// The server binds its own UDP socket, then supplies its local address via
// SetHostAddr. Only one client is supported per trial.
type Relay struct {
	conn       *net.UDPConn
	cfg        RelayConfig
	mu         sync.Mutex
	host, peer *net.UDPAddr
	fault      Fault
	faultAt    time.Time
	stats      RelayStats
	closed     chan struct{}
	once       sync.Once
	wg         sync.WaitGroup
	c2h, h2c   *packetQueue
}

func NewRelay(cfg RelayConfig) (*Relay, error) {
	if cfg.OneWayDelay < 0 || cfg.QueueBytes < 0 {
		return nil, errors.New("invalid relay delay or queue limit")
	}
	if cfg.QueueBytes == 0 {
		cfg.QueueBytes = 8 << 20
	}
	a, err := net.ResolveUDPAddr("udp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	c, err := net.ListenUDP("udp4", a)
	if err != nil {
		return nil, err
	}
	r := &Relay{conn: c, cfg: cfg, closed: make(chan struct{}), c2h: newPacketQueue(cfg.QueueBytes), h2c: newPacketQueue(cfg.QueueBytes)}
	r.wg.Add(3)
	go r.run()
	go r.sendLoop(r.c2h)
	go r.sendLoop(r.h2c)
	return r, nil
}
func (r *Relay) ClientAddr() net.Addr { return r.conn.LocalAddr() }
func (r *Relay) SetHostAddr(a net.Addr) error {
	u, ok := a.(*net.UDPAddr)
	if !ok {
		return errors.New("host address must be UDP")
	}
	r.mu.Lock()
	r.host = cloneUDP(u)
	r.mu.Unlock()
	return nil
}
func (r *Relay) Close() error {
	var err error
	r.once.Do(func() { close(r.closed); err = r.conn.Close(); r.c2h.close(); r.h2c.close(); r.wg.Wait() })
	return err
}
func (r *Relay) SetFault(f Fault) {
	r.mu.Lock()
	f.AfterHostBytes += r.stats.HostToClientBytes
	r.fault = f
	r.faultAt = time.Now()
	r.stats.FaultOnsetAt = r.faultAt.Add(f.StartAfter)
	r.stats.DroppedAt = time.Time{}
	r.stats.BlackoutReopenedAt = time.Time{}
	if f.Blackout {
		r.stats.BlackoutReopenedAt = r.stats.FaultOnsetAt.Add(f.BlackoutFor)
	}
	r.mu.Unlock()
}
func (r *Relay) Stats() RelayStats { r.mu.Lock(); defer r.mu.Unlock(); return r.stats }

func (r *Relay) run() {
	defer r.wg.Done()
	defer r.c2h.close()
	defer r.h2c.close()
	buf := make([]byte, 65535)
	var h2cOffset int64
	var nextC, nextH time.Time
	for {
		n, src, err := r.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		p := append([]byte(nil), buf[:n]...)
		r.mu.Lock()
		host := r.host
		if host == nil {
			r.mu.Unlock()
			continue
		}
		fromHost := src.IP.Equal(host.IP) && src.Port == host.Port
		var dst *net.UDPAddr
		var q *packetQueue
		var next *time.Time
		if fromHost {
			if r.peer == nil {
				r.mu.Unlock()
				continue
			}
			dst = cloneUDP(r.peer)
			q = r.h2c
			next = &nextH
			r.stats.HostToClientDatagrams++
			r.stats.HostToClientBytes += uint64(n)
			start := h2cOffset
			h2cOffset += int64(n)
			elapsed := time.Since(r.faultAt)
			f := r.fault
			armed := !r.faultAt.IsZero() && elapsed >= f.StartAfter
			drop := armed && uint64(start) >= f.AfterHostBytes && f.DropFinal && n >= f.MinDropBytes
			blackout := armed && f.Blackout && elapsed < f.StartAfter+f.BlackoutFor
			if drop || blackout {
				r.stats.DroppedDatagrams++
				r.stats.DroppedPayloadOffset = start
				r.stats.DroppedPayloadLength = n
				r.stats.DroppedAt = time.Now()
				if f.DropFinal {
					r.fault.DropFinal = false
				}
				r.mu.Unlock()
				continue
			}
		} else {
			r.peer = cloneUDP(src)
			dst = cloneUDP(host)
			q = r.c2h
			next = &nextC
			r.stats.ClientToHostDatagrams++
			r.stats.ClientToHostBytes += uint64(n)
		}
		now := time.Now()
		if next.Before(now) {
			*next = now
		}
		if r.cfg.BandwidthBPS > 0 {
			*next = next.Add(time.Duration(float64(n) * 8 / float64(r.cfg.BandwidthBPS) * float64(time.Second)))
		}
		due := next.Add(r.cfg.OneWayDelay)
		r.mu.Unlock()
		if !q.push(queuedPacket{payload: p, dst: dst, due: due}) {
			r.mu.Lock()
			r.stats.QueueOverflows++
			r.mu.Unlock()
			continue
		}
		// Queue high water is sampled after enqueue; each direction has its own cap.
		q.mu.Lock()
		queued := q.bytes
		q.mu.Unlock()
		r.mu.Lock()
		if queued > r.stats.PeakQueuedBytes {
			r.stats.PeakQueuedBytes = queued
		}
		r.mu.Unlock()
	}
}

func (r *Relay) sendLoop(q *packetQueue) {
	defer r.wg.Done()
	for {
		p, ok := q.pop()
		if !ok {
			return
		}
		t := time.NewTimer(time.Until(p.due))
		select {
		case <-t.C:
			_, err := r.conn.WriteToUDP(p.payload, p.dst)
			if err != nil {
				r.mu.Lock()
				select {
				case <-r.closed:
				default:
					r.stats.WriteErrors++
				}
				r.mu.Unlock()
			}
		case <-r.closed:
			if !t.Stop() {
				select {
				case <-t.C:
				default:
				}
			}
			return
		}
	}
}
func cloneUDP(a *net.UDPAddr) *net.UDPAddr {
	return &net.UDPAddr{IP: append(net.IP(nil), a.IP...), Port: a.Port, Zone: a.Zone}
}

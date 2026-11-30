package httpx

import (
	"sync"
	"time"

	"golang.org/x/time/rate"
)

type entry struct {
	l    *rate.Limiter
	seen time.Time
}

// Limiter adalah pembatas laju per kunci (IP, ClientID, atau UserSub). Entri lama
// dibersihkan berkala supaya peta tidak tumbuh tanpa batas untuk IP atau pengguna
// yang sudah tidak aktif.
type Limiter struct {
	mu    sync.Mutex
	m     map[string]*entry
	rate  rate.Limit
	burst int
	stop  chan struct{}
}

// NewLimiter membuat pembatas laju per menit.
func NewLimiter(perMin int) *Limiter {
	burst := perMin / 4
	if burst < 5 {
		burst = 5
	}
	l := &Limiter{m: map[string]*entry{}, rate: rate.Limit(float64(perMin) / 60), burst: burst, stop: make(chan struct{})}
	go l.gc()
	return l
}

// Allow mengembalikan true bila kunci masih punya jatah.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.m[key]
	if !ok {
		e = &entry{l: rate.NewLimiter(l.rate, l.burst)}
		l.m[key] = e
	}
	e.seen = time.Now()
	return e.l.Allow()
}

// Close menghentikan sumber daya yang dipegang.
func (l *Limiter) Close() { close(l.stop) }

func (l *Limiter) gc() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-l.stop:
			return
		case <-t.C:
			l.mu.Lock()
			for k, e := range l.m {
				if time.Since(e.seen) > 10*time.Minute {
					delete(l.m, k)
				}
			}
			l.mu.Unlock()
		}
	}
}

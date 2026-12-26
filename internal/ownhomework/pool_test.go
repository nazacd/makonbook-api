package ownhomework

import (
	"strconv"
	"sync"
	"testing"
	"time"
)

// More taps at once than the pool has connections: none of them waits for a
// second connection while it holds one.
func TestManyAtOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.exec(`UPDATE homework_settings SET per_day = 100`)
	n := int(w.pool.Config().MaxConns) * 3
	for i := range n {
		file := madeUp(500+i, 9)
		w.do(200, "POST", base+"/uploads", w.teacher, body{"key": key(i), "size": len(file), "subject": "math"})
		w.do(200, "PUT", base+"/uploads/"+key(i)+"/parts/0", w.teacher, file)
		w.exec(`UPDATE homework_uploads SET teacher_id = 11 WHERE key = $1`, key(i)) // each is out of the five kept
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				if status, out := w.raw("POST", base+"/uploads/"+key(i)+"/finish", w.other, nil); status != 201 {
					t.Errorf("%s: %d %v", strconv.Itoa(i), status, out)
				}
			})
		}
		wg.Wait()
	}()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("they wait for one another")
	}
}

package chdb

import "testing"

// Once Close has begun, no statement gets a connection.
func TestAcquireFailsAfterClose(t *testing.T) {
	e := &Engine{pool: make(chan *conn, 1), done: make(chan struct{})}
	e.pool <- &conn{}
	c, err := e.acquire()
	if err != nil {
		t.Fatal(err)
	}
	e.release(c)

	close(e.done)
	if _, err := e.acquire(); err != errClosed {
		t.Errorf("acquire after close: %v", err)
	}
	if len(e.pool) != 1 {
		t.Errorf("a refused acquire kept the connection: pool has %d", len(e.pool))
	}
}

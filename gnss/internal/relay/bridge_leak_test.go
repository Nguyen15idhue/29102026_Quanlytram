package relay

import (
	"bufio"
	"context"
	"io"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"cors/gnss/internal/rtcm"
)

// Plan 22: tái hiện rò goroutine khi phiên relay kết thúc sớm (EOF) trong khi
// context của job vẫn còn sống. Trước khi sửa, mỗi lần chạy rò 1 goroutine
// chờ ctx.Done() giữ kết nối; chạy lặp nhiều lần làm RSS tăng tới OOM.
func TestRunSessionDoesNotLeakGoroutineOnEarlyClose(t *testing.T) {
	upstream := newMockServer(t, func(_ *mockServer, conn net.Conn) {
		defer conn.Close()
		br := bufio.NewReader(conn)
		_, _ = readRequest(br)
		_, _ = io.WriteString(conn, "ICY 200 OK\r\n\r\n")
		// Đóng ngay sau header để phiên kết thúc EOF khi ctx job vẫn active.
	})
	downstream := newMockServer(t, downstreamHandler(downstreamOptions{}))
	cfg := testConfig(upstream, downstream, "source")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opts := Options{
		DialTimeout:      2 * time.Second,
		MonitorBuffer:    8,
		ReadBuffer:       1024,
		DownstreamBuffer: 8,
	}
	monitor := rtcm.NewMonitor(1 << 16)

	runtime.GC()
	time.Sleep(100 * time.Millisecond)
	before := runtime.NumGoroutine()

	const iterations = 30
	for i := 0; i < iterations; i++ {
		err := RunSession(ctx, cfg, opts, monitor, &Metrics{})
		if err != nil && !strings.Contains(err.Error(), "EOF") && !strings.Contains(err.Error(), "closed") {
			// Lỗi mạng khác cũng chấp nhận được; điều cần kiểm tra là goroutine.
			t.Logf("iteration %d: %v", i, err)
		}
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine()-before < iterations/2 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	after := runtime.NumGoroutine()
	if delta := after - before; delta > 5 {
		t.Fatalf("goroutine tăng %d sau %d phiên (before=%d after=%d): rò goroutine",
			delta, iterations, before, after)
	}
}

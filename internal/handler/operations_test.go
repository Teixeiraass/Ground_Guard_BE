package handler

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	mockdb "github.com/Teixeiraass/ground_guard_be/db/mock"
	"github.com/gin-gonic/gin"
	"github.com/golang/mock/gomock"
	"github.com/stretchr/testify/require"
)

func get(t *testing.T, server *Server, path string) *httptest.ResponseRecorder {
	t.Helper()
	recorder := httptest.NewRecorder()
	server.router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder
}

func TestLivenessNeedsNoDependencies(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	store.EXPECT().Ping(gomock.Any()).Times(0)

	recorder := get(t, newTestServer(t, store), "/healthz")
	require.Equal(t, http.StatusOK, recorder.Code)
	require.JSONEq(t, `{"status":"ok"}`, recorder.Body.String())
}

func TestReadinessFollowsTheDatabase(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	server := newTestServer(t, store)

	store.EXPECT().Ping(gomock.Any()).Return(nil)
	require.Equal(t, http.StatusOK, get(t, server, "/readyz").Code)

	// The load balancer must stop sending traffic, and the reason stays in
	// the logs: the response says nothing about the infrastructure.
	store.EXPECT().Ping(gomock.Any()).Return(errors.New("dial tcp 10.0.0.5:5432: connection refused"))
	recorder := get(t, server, "/readyz")
	require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
	require.NotContains(t, recorder.Body.String(), "10.0.0.5")
}

func TestEveryResponseCarriesARequestID(t *testing.T) {
	ctrl := gomock.NewController(t)
	recorder := get(t, newTestServer(t, mockdb.NewMockStore(ctrl)), "/api/v1/helper")
	require.NotEmpty(t, recorder.Header().Get("X-Request-Id"))
}

// A deploy sends SIGTERM while requests are running. They must finish; the
// server must then stop on its own.
func TestGracefulShutdownLetsInFlightRequestsFinish(t *testing.T) {
	ctrl := gomock.NewController(t)
	store := mockdb.NewMockStore(ctrl)
	server := newTestServer(t, store)

	started := make(chan struct{})
	server.router.GET("/slow-for-test", func(ctx *gin.Context) {
		close(started)
		time.Sleep(300 * time.Millisecond)
		ctx.String(http.StatusOK, "finished")
	})

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())

	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- server.Start(ctx, address) }()

	require.Eventually(t, func() bool {
		conn, err := net.DialTimeout("tcp", address, 50*time.Millisecond)
		if err != nil {
			return false
		}
		_ = conn.Close()
		return true
	}, 3*time.Second, 20*time.Millisecond, "server did not start listening")

	type result struct {
		status int
		body   string
		err    error
	}
	done := make(chan result, 1)
	go func() {
		rsp, err := http.Get(fmt.Sprintf("http://%s/slow-for-test", address))
		if err != nil {
			done <- result{err: err}
			return
		}
		defer rsp.Body.Close()
		body, _ := io.ReadAll(rsp.Body)
		done <- result{status: rsp.StatusCode, body: string(body)}
	}()

	<-started
	stop() // "SIGTERM" arrives mid-request

	got := <-done
	require.NoError(t, got.err, "the in-flight request must not be cut")
	require.Equal(t, http.StatusOK, got.status)
	require.Equal(t, "finished", got.body)

	select {
	case err := <-stopped:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop after draining")
	}

	_, err = net.DialTimeout("tcp", address, 100*time.Millisecond)
	require.Error(t, err, "no new connections after shutdown")
}

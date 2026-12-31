package bundle

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgproto3"
)

func TestQueryAuthenticatedValidatesPortsBeforeConnecting(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, port := range []string{"-1", "0", "65536", "18446744073709551616", "invalid", "1", "65535"} {
		for _, network := range []string{"tcp", "socket"} {
			t.Run(network+"/"+port, func(t *testing.T) {
				addr := net.JoinHostPort("127.0.0.1", port)
				if network == "socket" {
					t.Setenv("OBSERP_PG_PORT", port)
					addr = "/fake-postgres-socket"
				}
				_, err := queryAuthenticated(ctx, addr, "fake", "fake", "", "select 1")
				if port == "1" || port == "65535" {
					if !errors.Is(err, context.Canceled) {
						t.Fatalf("valid port rejected before canceled connection: %v", err)
					}
					return
				}
				if err == nil || err.Error() != "invalid private database port" {
					t.Fatalf("invalid port was not rejected with a redacted error before connecting: %v", err)
				}
			})
		}
	}
}

func TestQueryPostgresErrorOmitsSQLAndServerSecrets(t *testing.T) {
	addr, received := postgresFailureServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := queryPostgres(ctx, addr, "boombignose", "boombignose", "select hidden-sql-token")
	if err == nil {
		t.Fatal("expected server error")
	}
	select {
	case <-received:
	default:
		t.Fatal("query never reached the server; redaction was not exercised")
	}
	if strings.Contains(err.Error(), "hidden-sql-token") || strings.Contains(err.Error(), "server-secret") {
		t.Fatal("server error leaked a SQL literal or secret")
	}
}

func TestQuoteLiteralRefusesAQuote(t *testing.T) {
	if _, err := quoteLiteral("a'b"); err == nil {
		t.Fatal("quote accepted")
	}
}

func postgresFailureServer(t *testing.T) (string, <-chan struct{}) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	received := make(chan struct{})
	go func() {
		connection, err := listener.Accept()
		if err != nil {
			return
		}
		defer connection.Close()
		connection.SetDeadline(time.Now().Add(3 * time.Second))
		server := pgproto3.NewBackend(connection, connection)
		if _, err := server.ReceiveStartupMessage(); err != nil {
			return
		}
		server.Send(&pgproto3.AuthenticationOk{})
		server.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
		server.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
		server.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		if server.Flush() != nil {
			return
		}
		message, err := server.Receive()
		query, ok := message.(*pgproto3.Query)
		if err != nil || !ok || !strings.Contains(query.String, "hidden-sql-token") {
			return
		}
		close(received)
		server.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "XX000", Message: "hidden-sql-token server-secret"})
		server.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		server.Flush()
	}()
	return listener.Addr().String(), received
}

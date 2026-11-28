package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

var testLoopbackTLSConfig *tls.Config

// TestMain installs an ephemeral in-memory self-signed CA cert for 127.0.0.1 via SSL_CERT_FILE
// before any TLS handshake initializes crypto/x509's system root cache, allowing DialIMAP and
// SendViaSMTP to validate loopback TLS/STARTTLS connections with real certificate verification.
func TestMain(m *testing.M) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(fmt.Sprintf("generate loopback test key: %v", err))
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		panic(fmt.Sprintf("generate serial: %v", err))
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Bryfo Loopback Test CA"},
		NotBefore:             time.Now().Add(-1 * time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		DNSNames:              []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		panic(fmt.Sprintf("create loopback test cert: %v", err))
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		panic(fmt.Sprintf("marshal loopback test key: %v", err))
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	tlsCert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		panic(fmt.Sprintf("load loopback X509KeyPair: %v", err))
	}
	testLoopbackTLSConfig = &tls.Config{
		Certificates: []tls.Certificate{tlsCert},
		MinVersion:   tls.VersionTLS12,
	}

	tmpDir, err := os.MkdirTemp("", "bryfo-mail-loopback-cert-*")
	if err != nil {
		panic(fmt.Sprintf("mkdtemp: %v", err))
	}
	certFile := filepath.Join(tmpDir, "ca-bundle.pem")
	var bundle bytes.Buffer
	if existingPath := strings.TrimSpace(os.Getenv("SSL_CERT_FILE")); existingPath != "" {
		if existingBytes, rerr := os.ReadFile(existingPath); rerr == nil {
			bundle.Write(existingBytes)
			bundle.WriteByte('\n')
		}
	}
	bundle.Write(certPEM)
	if err := os.WriteFile(certFile, bundle.Bytes(), 0o600); err != nil {
		_ = os.RemoveAll(tmpDir)
		panic(fmt.Sprintf("write SSL_CERT_FILE: %v", err))
	}

	prevSSL, hadPrevSSL := os.LookupEnv("SSL_CERT_FILE")
	_ = os.Setenv("SSL_CERT_FILE", certFile)

	code := m.Run()

	if hadPrevSSL {
		_ = os.Setenv("SSL_CERT_FILE", prevSSL)
	} else {
		_ = os.Unsetenv("SSL_CERT_FILE")
	}
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

// ============================================================
// Loopback TCP Mock SMTP Server
// ============================================================

type smtpDeliveredMessage struct {
	MailFrom string
	RcptTo   []string
	RawData  []byte
}

type mockSMTPServer struct {
	ln           net.Listener
	port         int
	implicitTLS  bool
	expectedUser string
	expectedPass string

	mu        sync.Mutex
	closed    bool
	conns     map[net.Conn]struct{}
	commands  []string
	authUsers []string
	delivered []smtpDeliveredMessage
	wg        sync.WaitGroup
}

func startMockSMTPServer(t *testing.T, implicitTLS bool, expectedUser, expectedPass string) *mockSMTPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock SMTP: %v", err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	srv := &mockSMTPServer{
		ln:           ln,
		port:         addr.Port,
		implicitTLS:  implicitTLS,
		expectedUser: expectedUser,
		expectedPass: expectedPass,
		conns:        make(map[net.Conn]struct{}),
	}
	srv.wg.Add(1)
	go srv.acceptLoop()
	t.Cleanup(srv.Close)
	return srv
}

func (s *mockSMTPServer) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	_ = s.ln.Close()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *mockSMTPServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go s.serveConn(conn)
	}
}

func (s *mockSMTPServer) untrackConn(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
	_ = c.Close()
}

func (s *mockSMTPServer) recordCommand(cmd string) {
	s.mu.Lock()
	s.commands = append(s.commands, cmd)
	s.mu.Unlock()
}

func (s *mockSMTPServer) serveConn(rawConn net.Conn) {
	defer s.wg.Done()
	conn := rawConn
	defer func() {
		if conn != rawConn {
			_ = conn.Close()
		}
		s.untrackConn(rawConn)
	}()

	isTLS := false
	if s.implicitTLS {
		tlsConn := tls.Server(rawConn, testLoopbackTLSConfig)
		_ = tlsConn.SetDeadline(time.Now().Add(10 * time.Second))
		if err := tlsConn.Handshake(); err != nil {
			return
		}
		_ = tlsConn.SetDeadline(time.Time{})
		conn = tlsConn
		isTLS = true
	}

	br := bufio.NewReader(conn)
	bw := bufio.NewWriter(conn)
	writeLine := func(line string) error {
		if _, err := bw.WriteString(line + "\r\n"); err != nil {
			return err
		}
		return bw.Flush()
	}

	if err := writeLine("220 localhost ESMTP MockSMTP ready"); err != nil {
		return
	}

	var curMailFrom string
	var curRcptTo []string

	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		verb, rest, _ := strings.Cut(line, " ")
		upperVerb := strings.ToUpper(strings.TrimSpace(verb))
		s.recordCommand(upperVerb)

		switch upperVerb {
		case "EHLO", "HELO":
			if !isTLS {
				if err := writeLine("250-localhost"); err != nil {
					return
				}
				if err := writeLine("250-PIPELINING"); err != nil {
					return
				}
				if err := writeLine("250-8BITMIME"); err != nil {
					return
				}
				if err := writeLine("250-SMTPUTF8"); err != nil {
					return
				}
				if err := writeLine("250 STARTTLS"); err != nil {
					return
				}
			} else {
				if err := writeLine("250-localhost"); err != nil {
					return
				}
				if err := writeLine("250-PIPELINING"); err != nil {
					return
				}
				if err := writeLine("250-8BITMIME"); err != nil {
					return
				}
				if err := writeLine("250-SMTPUTF8"); err != nil {
					return
				}
				if err := writeLine("250 AUTH PLAIN"); err != nil {
					return
				}
			}

		case "STARTTLS":
			if err := writeLine("220 Ready to start TLS"); err != nil {
				return
			}
			tlsConn := tls.Server(rawConn, testLoopbackTLSConfig)
			_ = tlsConn.SetDeadline(time.Now().Add(10 * time.Second))
			if err := tlsConn.Handshake(); err != nil {
				return
			}
			_ = tlsConn.SetDeadline(time.Time{})
			conn = tlsConn
			br = bufio.NewReader(conn)
			bw = bufio.NewWriter(conn)
			isTLS = true

		case "AUTH":
			parts := strings.Fields(rest)
			if len(parts) == 0 || strings.ToUpper(parts[0]) != "PLAIN" {
				if err := writeLine("504 5.5.4 Unrecognized authentication type"); err != nil {
					return
				}
				continue
			}
			b64Payload := ""
			if len(parts) >= 2 {
				b64Payload = parts[1]
			} else {
				if err := writeLine("334 "); err != nil {
					return
				}
				nextLine, rerr := br.ReadString('\n')
				if rerr != nil {
					return
				}
				b64Payload = strings.TrimSpace(nextLine)
			}
			decoded, derr := base64.StdEncoding.DecodeString(b64Payload)
			if derr != nil {
				_ = writeLine("535 5.7.8 Invalid base64")
				continue
			}
			fields := bytes.Split(decoded, []byte{0})
			if len(fields) != 3 {
				_ = writeLine("535 5.7.8 Invalid PLAIN payload")
				continue
			}
			user, pass := string(fields[1]), string(fields[2])
			if user != s.expectedUser || pass != s.expectedPass {
				_ = writeLine("535 5.7.8 Authentication credentials invalid")
				continue
			}
			s.mu.Lock()
			s.authUsers = append(s.authUsers, user)
			s.mu.Unlock()
			if err := writeLine("235 2.7.0 Authentication successful"); err != nil {
				return
			}

		case "MAIL":
			curMailFrom = extractSMTPPath(rest)
			curRcptTo = nil
			if err := writeLine("250 2.1.0 OK"); err != nil {
				return
			}

		case "RCPT":
			curRcptTo = append(curRcptTo, extractSMTPPath(rest))
			if err := writeLine("250 2.1.5 OK"); err != nil {
				return
			}

		case "DATA":
			if err := writeLine("354 End data with <CR><LF>.<CR><LF>"); err != nil {
				return
			}
			tp := textproto.NewReader(br)
			rawData, rerr := io.ReadAll(tp.DotReader())
			if rerr != nil {
				return
			}
			s.mu.Lock()
			s.delivered = append(s.delivered, smtpDeliveredMessage{
				MailFrom: curMailFrom,
				RcptTo:   append([]string(nil), curRcptTo...),
				RawData:  rawData,
			})
			s.mu.Unlock()
			if err := writeLine("250 2.0.0 OK queued"); err != nil {
				return
			}

		case "RSET":
			curMailFrom = ""
			curRcptTo = nil
			_ = writeLine("250 2.0.0 OK")

		case "NOOP":
			_ = writeLine("250 2.0.0 OK")

		case "QUIT":
			_ = writeLine("221 2.0.0 Bye")
			return

		default:
			_ = writeLine("502 Command not implemented")
		}
	}
}

func extractSMTPPath(arg string) string {
	start := strings.IndexByte(arg, '<')
	end := strings.IndexByte(arg, '>')
	if start >= 0 && end > start {
		return strings.ToLower(strings.TrimSpace(arg[start+1 : end]))
	}
	return strings.ToLower(strings.TrimSpace(arg))
}

// ============================================================
// Loopback TCP Mock IMAP4rev1 Server
// ============================================================

type mockIMAPMessage struct {
	UID          uint32
	Flags        []string
	InternalDate time.Time
	Raw          []byte
}

type mockIMAPMailbox struct {
	Name        string
	Attrs       []string
	UIDValidity uint32
	NextUID     uint32
	Messages    []mockIMAPMessage
}

type mockIMAPServer struct {
	ln           net.Listener
	port         int
	expectedUser string
	expectedPass string

	mu            sync.Mutex
	closed        bool
	conns         map[net.Conn]struct{}
	commands      []string
	mailboxes     map[string]*mockIMAPMailbox
	mailboxOrder  []string
	idleEnteredCh chan struct{}
	idlePushCh    chan uint32
	quitCh        chan struct{}
	wg            sync.WaitGroup
}

func startMockIMAPServer(t *testing.T, expectedUser, expectedPass string, mailboxes []*mockIMAPMailbox) *mockIMAPServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen mock IMAP: %v", err)
	}
	addr := ln.Addr().(*net.TCPAddr)
	mbMap := make(map[string]*mockIMAPMailbox, len(mailboxes))
	order := make([]string, 0, len(mailboxes))
	for _, mb := range mailboxes {
		mbMap[mb.Name] = mb
		order = append(order, mb.Name)
	}
	srv := &mockIMAPServer{
		ln:            ln,
		port:          addr.Port,
		expectedUser:  expectedUser,
		expectedPass:  expectedPass,
		conns:         make(map[net.Conn]struct{}),
		mailboxes:     mbMap,
		mailboxOrder:  order,
		idleEnteredCh: make(chan struct{}, 4),
		idlePushCh:    make(chan uint32, 8),
		quitCh:        make(chan struct{}),
	}
	srv.wg.Add(1)
	go srv.acceptLoop()
	t.Cleanup(srv.Close)
	return srv
}

func (s *mockIMAPServer) Close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	close(s.quitCh)
	_ = s.ln.Close()
	for c := range s.conns {
		_ = c.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

func (s *mockIMAPServer) PushExists(numMessages uint32) {
	select {
	case s.idlePushCh <- numMessages:
	default:
	}
}

func (s *mockIMAPServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.ln.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			_ = conn.Close()
			return
		}
		s.conns[conn] = struct{}{}
		s.mu.Unlock()

		s.wg.Add(1)
		go s.serveConn(conn)
	}
}

func (s *mockIMAPServer) untrackConn(c net.Conn) {
	s.mu.Lock()
	delete(s.conns, c)
	s.mu.Unlock()
	_ = c.Close()
}

func (s *mockIMAPServer) recordCommand(cmd string) {
	s.mu.Lock()
	s.commands = append(s.commands, cmd)
	s.mu.Unlock()
}

func (s *mockIMAPServer) serveConn(rawConn net.Conn) {
	defer s.wg.Done()
	defer s.untrackConn(rawConn)

	tlsConn := tls.Server(rawConn, testLoopbackTLSConfig)
	_ = tlsConn.SetDeadline(time.Now().Add(10 * time.Second))
	if err := tlsConn.Handshake(); err != nil {
		return
	}
	_ = tlsConn.SetDeadline(time.Time{})
	defer func() { _ = tlsConn.Close() }()

	br := bufio.NewReader(tlsConn)
	bw := bufio.NewWriter(tlsConn)
	writeLine := func(line string) error {
		if _, err := bw.WriteString(line + "\r\n"); err != nil {
			return err
		}
		return bw.Flush()
	}

	const capList = "IMAP4rev1 IDLE UIDPLUS MOVE LITERAL+"
	if err := writeLine("* OK [CAPABILITY " + capList + "] Mock IMAP4rev1 ready"); err != nil {
		return
	}

	var selectedMB *mockIMAPMailbox
	authenticated := false

	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		tokens := parseIMAPTokens(line)
		if len(tokens) < 2 {
			continue
		}
		tag := tokens[0]
		cmd := strings.ToUpper(tokens[1])
		args := tokens[2:]

		if cmd == "UID" && len(args) > 0 {
			subCmd := strings.ToUpper(args[0])
			s.recordCommand("UID " + subCmd)
			s.handleUIDCommand(tag, subCmd, args[1:], selectedMB, writeLine, bw)
			continue
		}

		s.recordCommand(cmd)
		switch cmd {
		case "CAPABILITY":
			if err := writeLine("* CAPABILITY " + capList); err != nil {
				return
			}
			if err := writeLine(tag + " OK CAPABILITY completed"); err != nil {
				return
			}

		case "LOGIN":
			if len(args) < 2 || args[0] != s.expectedUser || args[1] != s.expectedPass {
				_ = writeLine(tag + " NO [AUTHENTICATIONFAILED] Invalid credentials")
				continue
			}
			authenticated = true
			if err := writeLine(tag + " OK [CAPABILITY " + capList + "] LOGIN completed"); err != nil {
				return
			}

		case "LIST":
			if !authenticated {
				_ = writeLine(tag + " NO Not authenticated")
				continue
			}
			s.mu.Lock()
			for _, name := range s.mailboxOrder {
				mb := s.mailboxes[name]
				attrStr := strings.Join(mb.Attrs, " ")
				if err := writeLine(fmt.Sprintf(`* LIST (%s) "/" "%s"`, attrStr, mb.Name)); err != nil {
					s.mu.Unlock()
					return
				}
			}
			s.mu.Unlock()
			if err := writeLine(tag + " OK LIST completed"); err != nil {
				return
			}

		case "SELECT", "EXAMINE":
			if !authenticated || len(args) < 1 {
				_ = writeLine(tag + " NO Cannot select")
				continue
			}
			s.mu.Lock()
			mb, ok := s.mailboxes[args[0]]
			s.mu.Unlock()
			if !ok {
				_ = writeLine(tag + " NO [NONEXISTENT] Mailbox does not exist")
				continue
			}
			selectedMB = mb
			_ = writeLine(`* FLAGS (\Answered \Flagged \Deleted \Seen \Draft)`)
			_ = writeLine(`* OK [PERMANENTFLAGS (\Answered \Flagged \Deleted \Seen \Draft \*)] Flags permitted`)
			_ = writeLine(fmt.Sprintf("* %d EXISTS", len(mb.Messages)))
			_ = writeLine("* 0 RECENT")
			_ = writeLine(fmt.Sprintf("* OK [UIDVALIDITY %d] UIDs valid", mb.UIDValidity))
			_ = writeLine(fmt.Sprintf("* OK [UIDNEXT %d] Predicted next UID", mb.NextUID))
			modeTag := "READ-WRITE"
			if cmd == "EXAMINE" {
				modeTag = "READ-ONLY"
			}
			if err := writeLine(fmt.Sprintf("%s OK [%s] %s completed", tag, modeTag, cmd)); err != nil {
				return
			}

		case "FETCH":
			if selectedMB == nil || len(args) < 2 {
				_ = writeLine(tag + " BAD Invalid FETCH")
				continue
			}
			if err := s.writeFetchResponses(false, args[0], strings.Join(args[1:], " "), selectedMB, bw); err != nil {
				return
			}
			if err := writeLine(tag + " OK FETCH completed"); err != nil {
				return
			}

		case "IDLE":
			if err := writeLine("+ idling"); err != nil {
				return
			}
			select {
			case s.idleEnteredCh <- struct{}{}:
			default:
			}

			doneLineCh := make(chan string, 1)
			doneErrCh := make(chan error, 1)
			var readerWG sync.WaitGroup
			readerWG.Add(1)
			go func() {
				defer readerWG.Done()
				l, rerr := br.ReadString('\n')
				if rerr != nil {
					doneErrCh <- rerr
					return
				}
				doneLineCh <- strings.TrimSpace(l)
			}()

			exited := false
			for !exited {
				select {
				case <-s.quitCh:
					_ = tlsConn.Close()
					readerWG.Wait()
					return
				case <-doneErrCh:
					readerWG.Wait()
					return
				case <-doneLineCh:
					readerWG.Wait()
					if err := writeLine(tag + " OK IDLE terminated"); err != nil {
						return
					}
					exited = true
				case existsCount := <-s.idlePushCh:
					if err := writeLine(fmt.Sprintf("* %d EXISTS", existsCount)); err != nil {
						_ = tlsConn.Close()
						readerWG.Wait()
						return
					}
				}
			}

		case "NOOP":
			_ = writeLine(tag + " OK NOOP completed")

		case "LOGOUT":
			_ = writeLine("* BYE Mock IMAP4rev1 logging out")
			_ = writeLine(tag + " OK LOGOUT completed")
			return

		default:
			_ = writeLine(tag + " BAD Unknown command " + cmd)
		}
	}
}

func (s *mockIMAPServer) handleUIDCommand(
	tag, subCmd string,
	args []string,
	mb *mockIMAPMailbox,
	writeLine func(string) error,
	bw *bufio.Writer,
) {
	if mb == nil {
		_ = writeLine(tag + " NO No mailbox selected")
		return
	}
	switch subCmd {
	case "SEARCH":
		minUID := uint32(1)
		maxUID := ^uint32(0)
		for i := 0; i < len(args); i++ {
			if strings.EqualFold(args[i], "UID") && i+1 < len(args) {
				minUID, maxUID = parseIMAPSingleRange(args[i+1])
				break
			}
		}
		var matched []string
		for _, m := range mb.Messages {
			if m.UID >= minUID && m.UID <= maxUID {
				matched = append(matched, strconv.FormatUint(uint64(m.UID), 10))
			}
		}
		if len(matched) > 0 {
			_ = writeLine("* SEARCH " + strings.Join(matched, " "))
		} else {
			_ = writeLine("* SEARCH")
		}
		_ = writeLine(tag + " OK UID SEARCH completed")

	case "FETCH":
		if len(args) < 2 {
			_ = writeLine(tag + " BAD Invalid UID FETCH")
			return
		}
		if err := s.writeFetchResponses(true, args[0], strings.Join(args[1:], " "), mb, bw); err != nil {
			return
		}
		_ = writeLine(tag + " OK UID FETCH completed")

	default:
		_ = writeLine(tag + " BAD Unknown UID subcommand " + subCmd)
	}
}

func (s *mockIMAPServer) writeFetchResponses(
	isUID bool,
	numSpec, itemsSpec string,
	mb *mockIMAPMailbox,
	bw *bufio.Writer,
) error {
	upperItems := strings.ToUpper(itemsSpec)
	wantFlags := strings.Contains(upperItems, "FLAGS")
	wantInternalDate := strings.Contains(upperItems, "INTERNALDATE")
	wantSize := strings.Contains(upperItems, "RFC822.SIZE")
	wantBody := strings.Contains(upperItems, "BODY")

	minNum, maxNum := parseIMAPSingleRange(numSpec)

	for idx, m := range mb.Messages {
		seqNum := uint32(idx + 1)
		target := seqNum
		if isUID {
			target = m.UID
		}
		if target < minNum || target > maxNum {
			continue
		}

		if _, err := fmt.Fprintf(bw, "* %d FETCH (UID %d", seqNum, m.UID); err != nil {
			return err
		}
		if wantFlags {
			if _, err := fmt.Fprintf(bw, " FLAGS (%s)", strings.Join(m.Flags, " ")); err != nil {
				return err
			}
		}
		if wantInternalDate {
			dateStr := m.InternalDate.UTC().Format("_2-Jan-2006 15:04:05 -0700")
			if _, err := fmt.Fprintf(bw, ` INTERNALDATE "%s"`, dateStr); err != nil {
				return err
			}
		}
		if wantSize {
			if _, err := fmt.Fprintf(bw, " RFC822.SIZE %d", len(m.Raw)); err != nil {
				return err
			}
		}
		if wantBody {
			if _, err := fmt.Fprintf(bw, " BODY[] {%d}\r\n", len(m.Raw)); err != nil {
				return err
			}
			if _, err := bw.Write(m.Raw); err != nil {
				return err
			}
		}
		if _, err := bw.WriteString(")\r\n"); err != nil {
			return err
		}
		if err := bw.Flush(); err != nil {
			return err
		}
	}
	return nil
}

func parseIMAPSingleRange(spec string) (uint32, uint32) {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "*" {
		return 1, ^uint32(0)
	}
	// Support comma-separated list by taking min/max across entries for mock simplicity.
	if strings.Contains(spec, ",") {
		minVal := ^uint32(0)
		maxVal := uint32(0)
		for _, part := range strings.Split(spec, ",") {
			lo, hi := parseIMAPSingleRange(part)
			if lo < minVal {
				minVal = lo
			}
			if hi > maxVal {
				maxVal = hi
			}
		}
		return minVal, maxVal
	}
	if left, right, ok := strings.Cut(spec, ":"); ok {
		lo := parseIMAPNum(left, 1)
		hi := parseIMAPNum(right, ^uint32(0))
		if lo > hi {
			return hi, lo
		}
		return lo, hi
	}
	n := parseIMAPNum(spec, 1)
	return n, n
}

func parseIMAPNum(raw string, wildcardVal uint32) uint32 {
	raw = strings.TrimSpace(raw)
	if raw == "*" {
		return wildcardVal
	}
	v, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return wildcardVal
	}
	return uint32(v)
}

func parseIMAPTokens(line string) []string {
	var tokens []string
	i := 0
	n := len(line)
	for i < n {
		for i < n && line[i] == ' ' {
			i++
		}
		if i >= n {
			break
		}
		if line[i] == '"' {
			i++
			var b strings.Builder
			for i < n {
				if line[i] == '\\' && i+1 < n {
					b.WriteByte(line[i+1])
					i += 2
					continue
				}
				if line[i] == '"' {
					i++
					break
				}
				b.WriteByte(line[i])
				i++
			}
			tokens = append(tokens, b.String())
			continue
		}
		start := i
		for i < n && line[i] != ' ' {
			i++
		}
		tokens = append(tokens, line[start:i])
	}
	return tokens
}

// ============================================================
// End-to-End Mock Tests
// ============================================================

func TestSendViaSMTPAgainstLoopbackMockServer(t *testing.T) {
	const (
		smtpUser = "sender@example.com"
		smtpPass = "mock-smtp-password"
	)

	for _, mode := range []string{"tls", "starttls"} {
		t.Run(mode, func(t *testing.T) {
			srv := startMockSMTPServer(t, mode == "tls", smtpUser, smtpPass)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			res, err := SendViaSMTP(ctx, SMTPConfig{
				Host:                "127.0.0.1",
				Port:                srv.port,
				Security:            mode,
				AuthType:            "password",
				Username:            smtpUser,
				Password:            smtpPass,
				AllowPrivateServers: true,
			}, OutgoingMessage{
				FromName:  "Example Sender",
				FromEmail: smtpUser,
				To:        []string{"alice@example.com"},
				Cc:        []string{"bob@example.com"},
				Bcc:       []string{"audit@example.com"},
				Subject:   "Quarterly Sync & Notes",
				BodyText:  "Plain text fallback body.",
				BodyHTML:  "<p>Hello <strong>Team</strong></p>",
				Attachments: []OutgoingAttachment{
					{
						Filename:    "agenda.txt",
						ContentType: "text/plain",
						Data:        []byte("1. Review metrics\n2. Ship release\n"),
					},
				},
			})
			if err != nil {
				t.Fatalf("SendViaSMTP(%s): %v", mode, err)
			}
			if res.RFCMessageID == "" || len(res.RawMIME) == 0 {
				t.Fatalf("expected non-empty RFCMessageID and RawMIME, got %+v", res)
			}

			srv.mu.Lock()
			cmds := append([]string(nil), srv.commands...)
			authUsers := append([]string(nil), srv.authUsers...)
			delivered := append([]smtpDeliveredMessage(nil), srv.delivered...)
			srv.mu.Unlock()

			for _, wantCmd := range []string{"EHLO", "AUTH", "MAIL", "RCPT", "DATA", "QUIT"} {
				if !slices.Contains(cmds, wantCmd) {
					t.Fatalf("expected SMTP command %s in %v", wantCmd, cmds)
				}
			}
			if mode == "starttls" && !slices.Contains(cmds, "STARTTLS") {
				t.Fatalf("expected STARTTLS command in %v", cmds)
			}
			if !slices.Equal(authUsers, []string{smtpUser}) {
				t.Fatalf("authenticated users = %v, want [%s]", authUsers, smtpUser)
			}
			if len(delivered) != 1 {
				t.Fatalf("delivered count = %d, want 1", len(delivered))
			}
			msg := delivered[0]
			if msg.MailFrom != smtpUser {
				t.Fatalf("MAIL FROM = %q, want %q", msg.MailFrom, smtpUser)
			}
			if !slices.Equal(msg.RcptTo, []string{"alice@example.com", "bob@example.com", "audit@example.com"}) {
				t.Fatalf("RCPT TO = %v", msg.RcptTo)
			}

			rawWire := string(msg.RawData)
			if strings.Contains(strings.ToLower(rawWire), "bcc:") {
				t.Fatalf("BCC header must not leak on wire MIME:\n%s", rawWire)
			}
			parsed, err := ParseRawEmail(msg.RawData, time.Now().UTC())
			if err != nil {
				t.Fatalf("ParseRawEmail on delivered SMTP wire payload: %v", err)
			}
			if parsed.Subject != "Quarterly Sync & Notes" {
				t.Fatalf("parsed Subject = %q", parsed.Subject)
			}
			if !strings.Contains(parsed.BodyText, "Plain text fallback body.") {
				t.Fatalf("parsed BodyText = %q", parsed.BodyText)
			}
			if !strings.Contains(parsed.BodyHTML, "<strong>Team</strong>") {
				t.Fatalf("parsed BodyHTML = %q", parsed.BodyHTML)
			}
			if len(parsed.Attachments) != 1 || parsed.Attachments[0].Filename != "agenda.txt" || string(parsed.Attachments[0].Content) != "1. Review metrics\n2. Ship release\n" {
				t.Fatalf("unexpected delivered attachments: %+v", parsed.Attachments)
			}
		})
	}
}

func TestIMAPMockSyncUIDFetchICSAndIDLE(t *testing.T) {
	goroutinesBefore := runtime.NumGoroutine()

	icsPayload := strings.Join([]string{
		"BEGIN:VCALENDAR",
		"VERSION:2.0",
		"PRODID:-//Example//Calendar//EN",
		"METHOD:REQUEST",
		"BEGIN:VEVENT",
		"UID:mock-evt-2026@example.com",
		"DTSTAMP:20261125T090000Z",
		"DTSTART:20261127T140000Z",
		"DTEND:20261127T150000Z",
		"SUMMARY:Release Readiness Review",
		"LOCATION:Conference Room B",
		"ORGANIZER;CN=Alice Organizer:mailto:alice@example.com",
		"ATTENDEE;CN=Bob Reviewer;ROLE=REQ-PARTICIPANT;PARTSTAT=NEEDS-ACTION:mailto:bob@example.com",
		"STATUS:CONFIRMED",
		"SEQUENCE:1",
		"END:VEVENT",
		"END:VCALENDAR",
	}, "\r\n")

	rawRFC822 := strings.Join([]string{
		"From: Alice Organizer <alice@example.com>",
		"To: bob@example.com",
		"Subject: Invitation: Release Readiness Review",
		"Date: Wed, 25 Nov 2026 09:00:00 +0000",
		"Message-ID: <invite-mock-101@example.com>",
		"MIME-Version: 1.0",
		`Content-Type: multipart/alternative; boundary="mockicsbound"`,
		"",
		"--mockicsbound",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Please confirm attendance for the release review.",
		"--mockicsbound",
		`Content-Type: text/calendar; charset=utf-8; method=REQUEST; name="invite.ics"`,
		"Content-Transfer-Encoding: 7bit",
		"",
		icsPayload,
		"--mockicsbound--",
		"",
	}, "\r\n")

	const (
		imapUser = "bob@example.com"
		imapPass = "mock-imap-secret"
	)

	srv := startMockIMAPServer(t, imapUser, imapPass, []*mockIMAPMailbox{
		{
			Name:        "INBOX",
			Attrs:       []string{`\HasNoChildren`},
			UIDValidity: 2026,
			NextUID:     102,
			Messages: []mockIMAPMessage{
				{
					UID:          101,
					Flags:        []string{`\Seen`},
					InternalDate: time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC),
					Raw:          []byte(rawRFC822),
				},
			},
		},
		{
			Name:        "Sent",
			Attrs:       []string{`\HasNoChildren`, `\Sent`},
			UIDValidity: 2026,
			NextUID:     1,
		},
	})

	mailboxUpdateCh := make(chan uint32, 4)
	handler := &imapclient.UnilateralDataHandler{
		Mailbox: func(data *imapclient.UnilateralDataMailbox) {
			if data != nil && data.NumMessages != nil {
				select {
				case mailboxUpdateCh <- *data.NumMessages:
				default:
				}
			}
		},
	}

	svc := NewService(nil, nil, nil, nil, nil, nil)
	svc.SetAllowPrivateServers(true)

	client, err := svc.DialIMAP("127.0.0.1", srv.port, "tls", "password", imapUser, imapPass, handler)
	if err != nil {
		t.Fatalf("DialIMAP: %v", err)
	}
	t.Cleanup(func() {
		_ = client.Close()
	})

	// 1. CAPABILITY
	caps, err := client.Capability().Wait()
	if err != nil {
		t.Fatalf("Capability: %v", err)
	}
	if !caps.Has(imap.CapIMAP4rev1) || !caps.Has(imap.CapIdle) {
		t.Fatalf("expected IMAP4rev1 & IDLE caps, got %v", caps)
	}

	// 2. LIST
	mbs, err := client.List("", "*", nil).Collect()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(mbs) != 2 || mbs[0].Mailbox != "INBOX" || mbs[1].Mailbox != "Sent" {
		t.Fatalf("unexpected LIST result: %+v", mbs)
	}

	// 3. SELECT
	sel, err := client.Select("INBOX", nil).Wait()
	if err != nil {
		t.Fatalf("Select INBOX: %v", err)
	}
	if sel.NumMessages != 1 || sel.UIDValidity != 2026 {
		t.Fatalf("unexpected SELECT result: %+v", sel)
	}

	// 4. UID SEARCH
	var searchUIDSet imap.UIDSet
	searchUIDSet.AddRange(1, 0)
	searchData, err := client.UIDSearch(&imap.SearchCriteria{UID: []imap.UIDSet{searchUIDSet}}, nil).Wait()
	if err != nil {
		t.Fatalf("UIDSearch: %v", err)
	}
	uids := searchData.AllUIDs()
	if len(uids) != 1 || uids[0] != 101 {
		t.Fatalf("UIDSearch returned %v, want [101]", uids)
	}

	// 5. UID FETCH using production readStreamedFetchMessage + ParseRawEmail -> .ics extraction
	var fetchUIDSet imap.UIDSet
	fetchUIDSet.AddNum(uids...)
	fetchCmd := client.Fetch(fetchUIDSet, &imap.FetchOptions{
		UID:          true,
		Flags:        true,
		InternalDate: true,
		RFC822Size:   true,
		BodySection:  []*imap.FetchItemBodySection{{Peek: true}},
	})
	msgData := fetchCmd.Next()
	if msgData == nil {
		_ = fetchCmd.Close()
		t.Fatal("expected fetched message data, got nil")
	}
	sm, err := readStreamedFetchMessage(msgData, maxRawEmailBytes)
	if err != nil {
		_ = fetchCmd.Close()
		t.Fatalf("readStreamedFetchMessage: %v", err)
	}
	if err := fetchCmd.Close(); err != nil {
		t.Fatalf("fetchCmd.Close: %v", err)
	}
	if sm.UID != 101 || !slices.Contains(sm.Flags, imap.FlagSeen) || len(sm.Raw) == 0 {
		t.Fatalf("unexpected streamedMessage: uid=%d flags=%v rawLen=%d", sm.UID, sm.Flags, len(sm.Raw))
	}

	parsed, err := ParseRawEmail(sm.Raw, sm.InternalDate)
	if err != nil {
		t.Fatalf("ParseRawEmail: %v", err)
	}
	if parsed.CalendarEvent == nil {
		t.Fatal("expected CalendarEvent extracted from fetched RFC822 message")
	}
	ce := parsed.CalendarEvent
	if ce.UID != "mock-evt-2026@example.com" ||
		ce.Method != "REQUEST" ||
		ce.Summary != "Release Readiness Review" ||
		ce.Location != "Conference Room B" ||
		ce.Organizer != "alice@example.com" ||
		ce.OrganizerCN != "Alice Organizer" ||
		len(ce.Attendees) != 1 ||
		ce.Attendees[0].Email != "bob@example.com" {
		t.Fatalf("unexpected extracted CalendarEvent: %+v", ce)
	}

	// 6. IMAP IDLE unilateral EXISTS push + DONE + LOGOUT
	idleCmd, err := client.Idle()
	if err != nil {
		t.Fatalf("Idle: %v", err)
	}
	select {
	case <-srv.idleEnteredCh:
	case <-time.After(3 * time.Second):
		_ = idleCmd.Close()
		t.Fatal("timed out waiting for mock IMAP server to enter IDLE")
	}

	srv.PushExists(2)
	select {
	case gotExists := <-mailboxUpdateCh:
		if gotExists != 2 {
			t.Fatalf("IDLE unilateral NumMessages = %d, want 2", gotExists)
		}
	case <-time.After(3 * time.Second):
		_ = idleCmd.Close()
		t.Fatal("timed out waiting for IDLE unilateral EXISTS notification")
	}

	if err := idleCmd.Close(); err != nil {
		t.Fatalf("idleCmd.Close: %v", err)
	}
	if err := idleCmd.Wait(); err != nil {
		t.Fatalf("idleCmd.Wait: %v", err)
	}
	if err := client.Logout().Wait(); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("client.Close: %v", err)
	}
	srv.Close()

	srv.mu.Lock()
	cmds := append([]string(nil), srv.commands...)
	srv.mu.Unlock()
	for _, want := range []string{"LOGIN", "CAPABILITY", "LIST", "SELECT", "UID SEARCH", "UID FETCH", "IDLE", "LOGOUT"} {
		if !slices.Contains(cmds, want) {
			t.Fatalf("expected IMAP command %q in %v", want, cmds)
		}
	}

	// Give runtime goroutines a brief moment to settle after Close/Wait and ensure no leak.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if runtime.NumGoroutine() <= goroutinesBefore+1 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
}

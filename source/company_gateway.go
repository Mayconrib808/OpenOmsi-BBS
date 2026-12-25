package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type companyGatewayBus struct {
	owner *companyGatewayPeer
	bus   string
}
type companyGatewayPeer struct {
	g         *companyGateway
	key       string
	upstream  *net.UDPConn
	remote    *net.UDPAddr
	clientIP  string
	createdAt time.Time
	// id and bus belong to g.mu; connection lifetime belongs to mu/closed.
	id            uint32
	admitted      bool // native loopback admission, protected by g.mu
	bus           string
	mu            sync.Mutex
	ws            *companyGatewayWS
	closed        atomic.Bool
	closedAt      atomic.Int64
	lastAt        atomic.Int64
	liveRequest   string
	livePlugin    string
	liveRequestAt time.Time
	closeOnce     sync.Once
}
type companyGateway struct {
	mu                          sync.Mutex
	closed                      bool
	ctx                         context.Context
	cancel                      context.CancelFunc
	udp                         *net.UDPConn
	web                         net.Listener
	http                        *http.Server
	reserveUDP                  *net.UDPConn
	reserveWeb                  net.Listener
	reserveFiles                net.Listener
	backendUDP                  *net.UDPAddr
	backendWeb                  string
	backendPort, backendWebPort int
	port, webPort               int
	releaseOnce                 sync.Once
	closeOnce                   sync.Once
	ready                       atomic.Bool
	managedPorts                bool
	backendBound                atomic.Bool
	filesEnabled                atomic.Bool
	adminClockAllowed           atomic.Bool
	protocol                    atomic.Int32
	nextPeer                    atomic.Uint64
	peers                       map[string]*companyGatewayPeer
	buses                       map[uint32]*companyGatewayBus
	catalog                     map[string]string
	mask                        string
	fleet                       []string
	session                     CompanySession
	client                      *http.Client
	wg                          sync.WaitGroup
	limit                       int
	adminPassword               string
	fileStreams                 map[*companyGatewayWS]net.Conn
	streamClients               map[string]int
	streamCount                 int
}

func newCompanyGateway(ctx context.Context, cfg companyHostConfig, session CompanySession, fleet []string, catalog map[string]string, mask string) (*companyGateway, error) {
	return newCompanyGatewayMode(ctx, cfg, session, fleet, catalog, mask, false)
}

func newCompanyGatewayMode(ctx context.Context, cfg companyHostConfig, session CompanySession, fleet []string, catalog map[string]string, mask string, managedPorts bool) (*companyGateway, error) {
	child, cancel := context.WithCancel(ctx)
	g := &companyGateway{managedPorts: managedPorts, ctx: child, cancel: cancel, peers: map[string]*companyGatewayPeer{}, buses: map[uint32]*companyGatewayBus{}, fileStreams: map[*companyGatewayWS]net.Conn{}, catalog: catalog, mask: mask, fleet: fleet, session: session, client: companyHostClient(), limit: 256}
	var err error
	g.udp, err = net.ListenUDP("udp4", &net.UDPAddr{Port: cfg.Port})
	if err != nil {
		cancel()
		return nil, fmt.Errorf("porta UDP %d indisponível: %w", cfg.Port, err)
	}
	g.web, err = net.Listen("tcp4", ":"+strconv.Itoa(cfg.WebPort))
	if err != nil {
		g.Close()
		return nil, fmt.Errorf("porta HTTP %d indisponível: %w", cfg.WebPort, err)
	}
	if !managedPorts {
		// The official simulator serves gameplay over UDP and native file streams
		// over TCP on the same backend port. Windows may reserve a UDP-selected
		// ephemeral port for TCP (notably on GitHub Actions runners). Reserve TCP
		// first, then the matching UDP port; retry if the pair is unavailable.
		for attempt := 0; attempt < 32; attempt++ {
			files, listenErr := net.Listen("tcp4", "127.0.0.1:0")
			if listenErr != nil {
				err = listenErr
				continue
			}
			port := files.Addr().(*net.TCPAddr).Port
			udp, listenErr := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
			if listenErr != nil {
				_ = files.Close()
				err = listenErr
				continue
			}
			g.reserveFiles, g.reserveUDP = files, udp
			g.backendPort = port
			g.backendUDP = udp.LocalAddr().(*net.UDPAddr)
			break
		}
		if g.reserveUDP == nil {
			// On some Windows runners the automatic TCP ephemeral range is wholly
			// excluded from UDP, so repeated :0 attempts cannot produce a shared
			// TCP+UDP port. Try unprivileged loopback ports below the usual dynamic
			// range as a fallback; always reserve BOTH sockets before accepting one.
			const minPort, portSpan = 30000, 12000
			seed := int(time.Now().UnixNano() % portSpan)
			for attempt := 0; attempt < 48; attempt++ {
				port := minPort + (seed+attempt*331)%portSpan
				files, listenErr := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
				if listenErr != nil {
					err = listenErr
					continue
				}
				udp, listenErr := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: port})
				if listenErr != nil {
					_ = files.Close()
					err = listenErr
					continue
				}
				g.reserveFiles, g.reserveUDP = files, udp
				g.backendPort = port
				g.backendUDP = udp.LocalAddr().(*net.UDPAddr)
				break
			}
		}
		if g.reserveUDP == nil {
			g.Close()
			return nil, fmt.Errorf("nenhuma porta TCP/UDP compartilhada disponível após 32 tentativas dinâmicas e 48 alternativas: %w", err)
		}
		g.reserveWeb, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			g.Close()
			return nil, err
		}
		g.backendWebPort = g.reserveWeb.Addr().(*net.TCPAddr).Port
		g.backendWeb = "http://127.0.0.1:" + strconv.Itoa(g.backendWebPort)
	}
	g.port, g.webPort = g.udp.LocalAddr().(*net.UDPAddr).Port, g.web.Addr().(*net.TCPAddr).Port
	g.http = &http.Server{Handler: http.HandlerFunc(g.serveHTTP), ReadHeaderTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10}
	g.wg.Add(2)
	go func() { defer g.wg.Done(); _ = g.http.Serve(g.web) }()
	go func() { defer g.wg.Done(); g.readUDP() }()
	return g, nil
}

// The child's record is local, per-launch and published only after both
// transports have bound. Never probe or forward to an unannounced port.
func (g *companyGateway) acceptManagedBackend(path string, pid int) (bool, error) {
	if !g.managedPorts || g.backendBound.Load() {
		return true, nil
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() || info.Size() > 128 {
		return false, fmt.Errorf("invalid managed server port record")
	}
	data, err := io.ReadAll(io.LimitReader(f, 129))
	if err != nil {
		return false, err
	}
	fields := strings.Fields(string(data))
	if len(data) > 128 || len(fields) != 3 {
		return false, fmt.Errorf("invalid managed server port record")
	}
	process, e1 := strconv.Atoi(fields[0])
	udp, e2 := strconv.Atoi(fields[1])
	web, e3 := strconv.Atoi(fields[2])
	if e1 != nil || e2 != nil || e3 != nil || process != pid ||
		udp < 1 || udp > 65535 || web < 1 || web > 65535 ||
		udp == web || udp == g.port || udp == g.webPort || web == g.webPort {
		return false, fmt.Errorf("invalid managed server process or ports")
	}
	g.backendPort, g.backendWebPort = udp, web
	g.backendUDP = &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: udp}
	g.backendWeb = "http://127.0.0.1:" + strconv.Itoa(web)
	g.backendBound.Store(true)
	return true, nil
}

func (g *companyGateway) releaseBackend() {
	g.releaseOnce.Do(func() {
		if g.reserveUDP != nil {
			_ = g.reserveUDP.Close()
		}
		if g.reserveWeb != nil {
			_ = g.reserveWeb.Close()
		}
		if g.reserveFiles != nil {
			_ = g.reserveFiles.Close()
		}
	})
}

// Probe only after the native child has exited, never while serving players.
// The public ports and user configuration do not change on a retry.
func (g *companyGateway) backendPortsOccupied() bool {
	if g.managedPorts {
		return false // This child binds its own sockets.
	}
	for _, port := range []int{g.backendPort, g.backendWebPort} {
		listener, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			return true
		}
		_ = listener.Close()
	}
	listener, err := net.ListenUDP("udp4", g.backendUDP)
	if err != nil {
		return true
	}
	_ = listener.Close()
	return false
}

func (g *companyGateway) Close() {
	g.closeOnce.Do(func() {
		g.mu.Lock()
		g.closed = true
		peers := make([]*companyGatewayPeer, 0, len(g.peers))
		for _, p := range g.peers {
			peers = append(peers, p)
		}
		for ws, upstream := range g.fileStreams {
			_ = ws.conn.Close()
			if upstream != nil {
				_ = upstream.Close()
			}
		}
		g.mu.Unlock()
		g.cancel()
		if g.http != nil {
			_ = g.http.Close()
		} else if g.web != nil {
			_ = g.web.Close()
		}
		if g.udp != nil {
			_ = g.udp.Close()
		}
		g.releaseBackend()
		for _, p := range peers {
			p.close()
		}
		g.wg.Wait()
		g.client.CloseIdleConnections()
	})
}

// A school, gaming venue or household may share a single public IP. Leave
// room for a full native P18 lobby without changing the wire limit.
const gatewayPendingPerIP = 64
const gatewayStreamsPerIP = 128
const gatewayPendingLifetime = 20 * time.Second

// Cloudflared is a local reverse proxy. Only loopback transports may carry
// its Cloudflare-provided client address. Direct requests cannot spoof it.
func gatewayClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "unknown"
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "unknown"
	}
	if ip.IsLoopback() {
		if forwarded := net.ParseIP(r.Header.Get("CF-Connecting-IP")); forwarded != nil {
			return forwarded.String()
		}
	}
	return ip.String()
}

func (g *companyGateway) reserveStream(ip string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed || g.streamCount >= companyGatewayStreamSlots || g.streamClients[ip] >= gatewayStreamsPerIP {
		return false
	}
	if g.streamClients == nil {
		g.streamClients = make(map[string]int)
	}
	g.streamClients[ip]++
	g.streamCount++
	return true
}

func (g *companyGateway) releaseStream(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.streamClients[ip]--
	g.streamCount--
	if g.streamClients[ip] == 0 {
		delete(g.streamClients, ip)
	}
}

func (g *companyGateway) newPeer(key string, remote *net.UDPAddr, source ...string) *companyGatewayPeer {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed || !g.ready.Load() {
		return nil
	}
	if p := g.peers[key]; p != nil {
		return p
	}
	if len(g.peers) >= g.limit {
		return nil
	}
	ip := "unknown"
	if remote != nil {
		ip = remote.IP.String()
	} else if len(source) > 0 {
		ip = source[0]
	}
	pending := 0
	for _, peer := range g.peers {
		if peer.clientIP == ip && peer.id == 0 && !peer.admitted {
			pending++
		}
	}
	if pending >= gatewayPendingPerIP {
		return nil
	}
	for id, record := range g.buses {
		if at := record.owner.closedAt.Load(); at != 0 && time.Since(time.Unix(0, at)) > 150*time.Second {
			delete(g.buses, id)
		}
	}
	if len(g.buses) >= 4096 {
		return nil
	}
	upstream, err := net.DialUDP("udp4", nil, g.backendUDP)
	if err != nil {
		return nil
	}
	p := &companyGatewayPeer{g: g, key: key, upstream: upstream, remote: remote, clientIP: ip, createdAt: time.Now()}
	p.lastAt.Store(time.Now().UnixNano())
	g.peers[key] = p
	g.wg.Add(1)
	go func() { defer g.wg.Done(); defer p.close(); p.readNative() }()
	return p
}

func (p *companyGatewayPeer) close() {
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		p.closedAt.Store(time.Now().UnixNano())
		_ = p.upstream.Close()
		p.mu.Lock()
		if p.ws != nil {
			_ = p.ws.conn.Close()
		}
		p.mu.Unlock()
		p.g.mu.Lock()
		if p.g.peers[p.key] == p {
			delete(p.g.peers, p.key)
		}
		p.g.mu.Unlock()
	})
}

// The native child publishes only admitted loopback UDP ports. They govern
// transport timeouts, never player actions. The game validates every command.
func (g *companyGateway) watchAdmissions(path string, pid int) {
	defer g.wg.Done()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	var last time.Time
	for {
		select {
		case <-g.ctx.Done():
			return
		case <-tick.C:
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 || info.ModTime() == last {
			continue
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, 4097))
		f.Close()
		if err == nil && len(data) <= 4096 && g.applyAdmissions(data, pid, info.ModTime()) {
			last = info.ModTime()
		}
	}
}

func (g *companyGateway) applyAdmissions(data []byte, pid int, written time.Time) bool {
	fields := strings.Fields(string(data))
	if len(fields) < 1 || len(fields) > 65 || fields[0] != strconv.Itoa(pid) {
		return false
	}
	ports := map[int]bool{}
	for _, s := range fields[1:] {
		n, err := strconv.Atoi(s)
		if err != nil || n <= 0 || n > 65535 || ports[n] {
			return false
		}
		ports[n] = true
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, p := range g.peers {
		if p.closed.Load() || p.createdAt.After(written) {
			continue
		}
		addr, ok := p.upstream.LocalAddr().(*net.UDPAddr)
		p.admitted = ok && addr.IP.IsLoopback() && ports[addr.Port]
	}
	return true
}

func (p *companyGatewayPeer) expiredPending(now time.Time) bool {
	p.g.mu.Lock()
	defer p.g.mu.Unlock()
	return p.id == 0 && !p.admitted && now.Sub(p.createdAt) >= gatewayPendingLifetime
}

func (p *companyGatewayPeer) send(packet []byte) error {
	if p.closed.Load() || p.expiredPending(time.Now()) {
		return net.ErrClosed
	}
	p.lastAt.Store(time.Now().UnixNano())
	if p.g.networkProtocol() != 20 {
		if handled, err := p.liveTripRequest(packet); handled {
			return err
		}
	}
	p.g.mu.Lock()
	data, err := p.g.incoming(p, packet)
	p.g.mu.Unlock()
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	_ = p.upstream.SetWriteDeadline(time.Now().Add(4 * time.Second))
	_, err = p.upstream.Write(data)
	return err
}

func (p *companyGatewayPeer) sendClient(packet []byte) error {
	if len(packet) > companyGatewayPacketLimit {
		return fmt.Errorf("datagrama muito grande")
	}
	if p.remote != nil {
		_, err := p.g.udp.WriteToUDP(packet, p.remote)
		return err
	}
	p.mu.Lock()
	ws := p.ws
	p.mu.Unlock()
	if ws == nil {
		return net.ErrClosed
	}
	return ws.write(2, packet)
}

func (p *companyGatewayPeer) readNative() {
	buf := make([]byte, companyGatewayPacketLimit+1)
	for {
		if p.expiredPending(time.Now()) {
			return
		}
		_ = p.upstream.SetReadDeadline(time.Now().Add(time.Second))
		n, err := p.upstream.Read(buf)
		if err != nil {
			if ne, ok := err.(net.Error); ok && ne.Timeout() && !p.closed.Load() && p.g.ctx.Err() == nil && time.Since(time.Unix(0, p.lastAt.Load())) < 120*time.Second {
				continue
			}
			return
		}
		if n > companyGatewayPacketLimit {
			continue
		}
		p.g.mu.Lock()
		packet := p.g.outgoing(p, buf[:n])
		p.g.mu.Unlock()
		if err := p.sendClient(packet); err != nil {
			return
		}
	}
}

func (g *companyGateway) readUDP() {
	buf := make([]byte, companyGatewayPacketLimit+1)
	for {
		n, remote, err := g.udp.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n > companyGatewayPacketLimit {
			continue
		}
		key := "udp:" + remote.String()
		g.mu.Lock()
		p := g.peers[key]
		g.mu.Unlock()
		if p == nil {
			text := string(buf[:n])
			if !strings.HasPrefix(text, "HELLO|") && !strings.HasPrefix(text, "DISCOVER|") {
				continue
			}
			p = g.newPeer(key, remote)
		}
		if p != nil {
			if err := p.send(buf[:n]); err != nil {
				_ = p.sendClient([]byte(fmt.Sprintf("REJECT|%d|%s", g.networkProtocol(), err)))
				p.close()
			}
		}
	}
}

func (g *companyGateway) adaptStatus(status companyHostStatus) (companyHostStatus, error) {
	var vehicles []string
	var joined string
	if json.Unmarshal(status.Vehicles, &joined) == nil {
		for _, s := range strings.Split(joined, ";") {
			if strings.TrimSpace(s) != "" {
				vehicles = append(vehicles, s)
			}
		}
	} else if err := json.Unmarshal(status.Vehicles, &vehicles); err != nil {
		return status, fmt.Errorf("o servidor oficial não informou seus modelos locais")
	}
	if g.filesEnabled.Load() {
		if len(vehicles) != 0 {
			return status, fmt.Errorf("native bus transfers require an unrestricted vehicle list")
		}
	} else if !status.FreePlayerVehicles || len(vehicles) != 0 {
		want := map[string]bool{}
		for _, s := range g.fleet {
			want[companyGatewayBusKey(s)] = true
		}
		if len(vehicles) != len(want) {
			return status, fmt.Errorf("o servidor selecionado não aplicou a configuração de modelos locais")
		}
		for _, s := range vehicles {
			if !want[companyGatewayBusKey(s)] {
				return status, fmt.Errorf("o servidor selecionado alterou a configuração de modelos locais")
			}
			delete(want, companyGatewayBusKey(s))
		}
		if len(want) != 0 {
			return status, fmt.Errorf("o servidor selecionado repetiu um modelo local")
		}
	}
	status.FreePlayerVehicles = true
	status.Vehicles = json.RawMessage(`[]`)
	if err := validateCompanyHostStatus(status, g.session, nil); err != nil {
		return status, err
	}
	// Freeze the wire version once this gateway has read a valid server status.
	// A server restart with another protocol needs a new map session.
	if !g.protocol.CompareAndSwap(0, int32(status.Protocol)) && g.networkProtocol() != status.Protocol {
		return status, fmt.Errorf("native server protocol changed during the session; restart HostAgent")
	}
	return status, nil
}

func (g *companyGateway) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.RawQuery != "" {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if g.managedPorts && !g.backendBound.Load() {
		http.Error(w, "server loading", http.StatusServiceUnavailable)
		return
	}
	if r.URL.Path == "/ws" {
		g.serveWS(w, r)
		return
	}
	if r.URL.Path == "/tcp" {
		ip := gatewayClientIP(r)
		if !g.reserveStream(ip) {
			http.Error(w, "too many connections", http.StatusTooManyRequests)
			return
		}
		defer g.releaseStream(ip)
		if g.filesEnabled.Load() {
			g.serveFiles(w, r)
		} else {
			g.serveUploadsDisabled(w, r)
		}
		return
	}
	path := r.URL.Path
	if path != "/status" && path != "/status.json" && path != "/players" && path != "/players.json" && path != "/icon.png" {
		http.NotFound(w, r)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, g.backendWeb+path, nil)
	if err != nil {
		http.Error(w, "server unavailable", http.StatusServiceUnavailable)
		return
	}
	resp, err := g.client.Do(req)
	if err != nil {
		http.Error(w, "server loading", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(resp.StatusCode)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (256<<10)+1))
	if err != nil || len(data) > 256<<10 {
		http.Error(w, "invalid server response", http.StatusBadGateway)
		return
	}
	if strings.HasPrefix(path, "/status") {
		var status companyHostStatus
		var raw map[string]json.RawMessage
		if json.Unmarshal(data, &status) != nil || json.Unmarshal(data, &raw) != nil {
			http.Error(w, "invalid server status", http.StatusBadGateway)
			return
		}
		if _, err := g.adaptStatus(status); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		raw["vehicles"] = json.RawMessage(`[]`)
		raw["free_player_vehicles"] = json.RawMessage(`true`)
		raw["bbs_bus_transfers"], _ = json.Marshal(g.filesEnabled.Load())
		// Explicit HostAgent opt-in, and only after the original company-clock
		// synchronization succeeded. The client keeps the server time afterward.
		raw["bbs_admin_time_authoritative"], _ = json.Marshal(g.adminClockAllowed.Load() && g.ready.Load())
		raw["bbs_vehicle_adapter"], _ = json.Marshal(fmt.Sprintf("protocol-%d", status.Protocol))
		data, err = json.Marshal(raw)
	} else if strings.HasPrefix(path, "/players") {
		var players []map[string]json.RawMessage
		if err = json.Unmarshal(data, &players); err == nil {
			g.mu.Lock()
			for _, player := range players {
				var id uint32
				var bus string
				if json.Unmarshal(player["id"], &id) == nil && json.Unmarshal(player["bus"], &bus) == nil && bus != "" {
					if record := g.buses[id]; record != nil {
						player["bus"], _ = json.Marshal(record.bus)
					}
				}
			}
			g.mu.Unlock()
			data, err = json.Marshal(players)
		}
	}
	if err != nil {
		http.Error(w, "invalid server response", http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if path == "/icon.png" {
		w.Header().Set("Content-Type", "image/png")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	_, _ = w.Write(data)
}

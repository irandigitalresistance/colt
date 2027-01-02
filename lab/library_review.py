"""COLT compatibility decisions, keyed by the exact library guide title.

Keep one decision per guide. Route IDs refer to the common registry. Mapping a
project to a protocol never certifies that project's release or every mode.
"""

V2 = [f"{protocol}-{carrier}" for protocol in ("vless", "vmess", "trojan")
      for carrier in ("tls", "ws", "http", "grpc", "httpupgrade", "quic")]
SS = ["shadowsocks", "shadowsocks-2022"]
OVPN = ["openvpn-tcp", "openvpn-udp"]
MASQUE = ["connect-udp", "connect-ip"]
BOX = ["wireguard", *OVPN, *SS, "hysteria2", "hysteria", "tuic", "https-connect", "ssh", *V2, "openconnect"]

# The role, exact route IDs and a reason remain visible via colt-client catalog.
REVIEW = {
    "Xray-core": ("protocol", [*V2, *SS], "Shares the VLESS, VMess, Trojan and Shadowsocks families. COLT uses its own paired configurations, without running Xray."),
    "V2Ray Core": ("protocol", [*V2, "shadowsocks"], "Shares proxy families and transport types. Matching a family does not establish interoperability with each V2Ray version."),
    "sing-box": ("embedded", BOX, "The linked engine runs both ends where supported, with separate COLT listeners for the SSH and OpenConnect servers."),
    "Shadowsocks C": ("legacy", [], "This historical implementation predates the authenticated modes in the profile. A legacy cipher would require a separate security decision."),
    "Shadowsocks Go": ("legacy", [], "The older Go implementation uses a different cipher set. Its project name alone cannot establish compatibility."),
    "Shadowsocks Rust": ("protocol", SS, "COLT exercises a classic AEAD suite and a 2022 suite through the shared engine. No Rust process runs."),
    "Outline Tunnel Server": ("protocol", ["shadowsocks"], "The shared transport is Shadowsocks AEAD. Outline access keys and management endpoints are outside this profile."),
    "Outline Server": ("management", [], "Manages access to an Outline tunnel server. The transport is counted above."),
    "Trojan": ("protocol", ["trojan-tls"], "TCP with TLS is tested end to end, including a datagram sent inside the proxy session."),
    "Trojan-Go": ("protocol", ["trojan-tls", "trojan-ws"], "TLS and WebSocket carriers overlap. The original implementation and its multiplexing extensions have no separate test."),
    "Hysteria": ("protocol", ["hysteria", "hysteria2"], "The two generations have separate QUIC listeners and credentials. Both carry streams and datagrams."),
    "TUIC": ("protocol", ["tuic"], "Uses the TUIC v5 family. Both stream and packet forwarding must reply for a pass."),
    "NaïveProxy": ("protocol", ["naive-h2", "naive-h3"], "HTTP/2 and HTTP/3 CONNECT with Naïve record framing to the sing-box server. COLT uses Go TLS and zero optional client padding. Native Chromium behavior remains untested."),
    "Tor": ("overlay", [], "A Tor circuit needs a directory and participating relays. A single COLT gateway supplies neither."),
    "Tor Browser": ("application", [], "Browser with a Tor client. Browser behavior requires a separate application test."),
    "Orbot for Android": ("application", [], "An Android front end for Tor. Its device VPN would compete with the COLT VPN."),
    "Rdsys": ("infrastructure", [], "Distributes bridge information. It does not carry the user connection."),
    "Lyrebird": ("overlay", [], "Pluggable transports for a bridge deployment. The profile does not provision a Tor bridge or its transport manager."),
    "Snowflake": ("overlay", [], "Requires a broker, proxies and a bridge. A local QUIC reply cannot validate the volunteer network."),
    "WebTunnel": ("overlay", [], "A Tor bridge transport requires a compatible bridge and frontend. A WebSocket check is insufficient."),
    "Psiphon Tunnel Core": ("overlay", [], "Production access depends on Psiphon server entries and compatible services. A plain SSH connection is insufficient."),
    "Psiphon Conduit": ("infrastructure", [], "A participant in the Psiphon relay system, with separate registration and discovery."),
    "Lantern Headless Client": ("overlay", [], "Client discovery and relay access depend on Lantern infrastructure outside this pair."),
    "I2P": ("overlay", [], "An I2P router joins a peer network and needs destinations or an outproxy."),
    "Conjure": ("infrastructure", [], "Requires cooperation from an on-path network and registration infrastructure."),
    "wireguard-go": ("embedded", ["wireguard"], "The original Go implementation serves legacy diagnostics. The v2 route uses the sing-box WireGuard implementation."),
    "AmneziaWG Go": ("embedded", ["amneziawg-go"], "Runs upstream AmneziaWG Go with independent keys in WireGuard-compatible mode. Special obfuscation parameters are not tested."),
    "OpenVPN": ("protocol", OVPN, "Two TLS-authenticated OpenVPN endpoints run over TCP and UDP. The shared engine handles the IP stack."),
    "OpenVPN 3 Core": ("protocol", OVPN, "A second implementation of the client protocol. No independent OpenVPN 3 binary is launched."),
    "OpenConnect": ("protocol", ["openconnect"], "CSTP over TLS with direct session authentication. DTLS, browser login and other vendor protocols are outside this test."),
    "ocserv": ("protocol", ["openconnect"], "COLT provides the CSTP server side for the same route. No external ocserv daemon is installed."),
    "strongSwan": ("requires-runtime", [], "IKEv2 and IPsec need a matching key manager and packet policy on every platform. No IPsec backend is bundled."),
    "SoftEther VPN": ("requires-runtime", [], "The native hub protocol needs its own backend. SoftEther’s optional OpenVPN compatibility cannot establish a native pass."),
    "Windscribe Desktop": ("application", [], "Provider application requiring its own authorization. Its underlying protocols may overlap with other rows."),
    "Portable OpenSSH": ("protocol", ["ssh"], "Pinned SSH host key and authenticated TCP forwarding through Go SSH. Neither a shell nor an OpenSSH daemon is provided."),
    "Briar": ("application", [], "Carries Briar messages between contacts. It cannot provide a general device route."),
    "Signal TLS Proxy": ("application", [], "Forwards Signal traffic to specific Signal services. The COLT verifier is outside that destination set."),
    "Telegram MTProxy": ("application", [], "Speaks a Telegram-specific proxy protocol for Telegram data centers."),
    "Ceno Browser for Android": ("application", [], "Browser and distributed web cache. It requires a page retrieval test."),
    "Ouinet": ("content", [], "Distributes web content via peers and caches. A route probe would miss cache and peer behavior."),
    "Kubo": ("content", [], "Retrieves content by identifier over IPFS. Its natural test is retrieval of a known object."),
    "qBittorrent": ("content", [], "Transfers torrent pieces through a swarm, requiring a seeded fixture and peer."),
    "rsync": ("content", [], "Synchronizes files over a transport. It could be a workload on the SSH path but is not a new route."),
    "libkiwix": ("content", [], "Reads offline ZIM archives and can work without a network connection."),
    "Unbound": ("dns", [], "A recursive resolver. The lab DNS fixture exercises name lookup without running Unbound."),
    "CoreDNS": ("dns", [], "A DNS server with configurable plugins. A resolver answer cannot certify which server produced it."),
    "AdGuard DNSProxy": ("dns", [], "Relays DNS requests to resolvers. It needs a DNS-specific upstream test."),
    "Stubby": ("dns", [], "A local DNS-over-TLS stub needing a separate TLS resolver."),
    "dnscrypt-proxy": ("dns", [], "Client for encrypted DNS. Resolver discovery and authentication require a separate DNS test."),
    "doh-server": ("dns", [], "Serves DNS over HTTPS. Legacy DoH checks do not certify this implementation."),
    "odoh-go": ("dns", [], "Oblivious DNS separates relay and target roles. One ordinary DoH exchange cannot test it."),
    "NGINX": ("infrastructure", [], "Can terminate TLS or forward HTTP connections. Those server roles do not identify a client transport."),
    "aioquic": ("component", [], "Python QUIC and HTTP/3 implementation. Its API needs a specific higher-level protocol."),
    "quiche": ("component", [], "Rust QUIC implementation. A generic QUIC handshake cannot prove a usable COLT route."),
    "quic-go": ("embedded", MASQUE, "Runs the HTTP/3 sessions for both MASQUE methods. The engine’s other QUIC transports use a separate dependency."),
    "masque-go": ("embedded", ["connect-udp"], "CONNECT-UDP uses a dedicated HTTP/3 listener and an authenticated datagram exchange. It is unavailable to TCP flows."),
    "connect-ip-go": ("embedded", ["connect-ip"], "CONNECT-IP assigns an address and advertises permitted routes over HTTP/3. Both TCP and UDP cross the IP tunnel."),
    "3x-ui": ("management", [], "Manages Xray configurations and accounts. See the Xray protocol families above."),
    "x-ui (vaxilu)": ("management", [], "A control panel for an underlying proxy server, without a separate wire format."),
    "x-ui (alireza0)": ("management", [], "A panel variant managing proxy settings. Testing it requires administrative API checks."),
    "Marzban": ("management", [], "Manages users and Xray nodes. Its subscriptions are separate from transport negotiation."),
    "Hiddify Manager": ("management", [], "Deploys and manages multiple services. Its administrative workflow is outside a connection test."),
    "Remnawave Backend": ("management", [], "A control service for users, nodes and subscriptions. It has no client data channel of its own."),
    "OONI Probe CLI": ("measurement", [], "Measures network conditions. The local lab does not run public measurement campaigns."),
    "curl and libcurl": ("supporting-check", [], "The lab uses curl to verify a separate HTTPS transaction before and after fallback."),
    "Nova Tunneling": ("protocol", ["bale"], "COLT uses authorized Meet data channels with its own authenticated framing. Both participants need separate room grants. Local LiveKit tests cover TCP and UDP. Live BALE availability and Nova client interoperability are unverified."),
}

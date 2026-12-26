use std::io;
use std::net::{IpAddr, Ipv4Addr, Ipv6Addr};

use ureq::config::Config;
use ureq::http::Uri;
use ureq::unversioned::resolver::{DefaultResolver, ResolvedSocketAddrs, Resolver};
use ureq::unversioned::transport::NextTimeout;
use ureq::Error;

/// Returns true ONLY when `ip` is a globally routable unicast public IP address.
/// Explicitly rejects loopback, RFC1918 private, link-local / cloud metadata,
/// CGNAT (100.64.0.0/10), multicast, broadcast, unspecified, documentation,
/// benchmarking, ULA IPv6, and IPv4-mapped IPv6 addresses wrapping any non-public IPv4.
pub fn is_public_global_ip(ip: IpAddr) -> bool {
    match ip {
        IpAddr::V4(v4) => is_public_ipv4(v4),
        IpAddr::V6(v6) => is_public_ipv6(v6),
    }
}

fn is_public_ipv4(ip: Ipv4Addr) -> bool {
    let [a, b, c, _d] = ip.octets();
    if ip.is_loopback()
        || ip.is_private()
        || ip.is_link_local()
        || ip.is_broadcast()
        || ip.is_multicast()
        || ip.is_unspecified()
        || ip.is_documentation()
    {
        return false;
    }
    // 0.0.0.0/8 ("this network")
    if a == 0 {
        return false;
    }
    // 100.64.0.0/10 (CGNAT / Tailscale)
    if a == 100 && (64..=127).contains(&b) {
        return false;
    }
    // 192.0.0.0/24 (IETF protocol assignments)
    if a == 192 && b == 0 && c == 0 {
        return false;
    }
    // 198.18.0.0/15 (benchmarking)
    if a == 198 && (b == 18 || b == 19) {
        return false;
    }
    // 240.0.0.0/4 (reserved / future use)
    if a >= 240 {
        return false;
    }
    true
}

fn is_public_ipv6(ip: Ipv6Addr) -> bool {
    if let Some(v4) = ip.to_ipv4_mapped() {
        return is_public_ipv4(v4);
    }
    // Deprecated IPv4-compatible IPv6 ::a.b.c.d (excluding :: and ::1)
    let segs = ip.segments();
    if segs[0..6] == [0, 0, 0, 0, 0, 0] {
        return false;
    }
    if ip.is_loopback() || ip.is_multicast() || ip.is_unspecified() {
        return false;
    }
    // Unique Local Addresses fc00::/7
    if (segs[0] & 0xfe00) == 0xfc00 {
        return false;
    }
    // Link-local fe80::/10
    if (segs[0] & 0xffc0) == 0xfe80 {
        return false;
    }
    // Site-local deprecated fec0::/10
    if (segs[0] & 0xffc0) == 0xfec0 {
        return false;
    }
    // Documentation 2001:db8::/32
    if segs[0] == 0x2001 && segs[1] == 0x0db8 {
        return false;
    }
    // Require Global Unicast 2000::/3
    (segs[0] & 0xe000) == 0x2000
}

pub fn is_blocked_hostname(host: &str) -> bool {
    let h = host.trim().trim_end_matches('.').to_ascii_lowercase();
    if h.is_empty() {
        return true;
    }
    if h == "localhost"
        || h.ends_with(".localhost")
        || h.ends_with(".local")
        || h.ends_with(".internal")
        || h.ends_with(".lan")
        || h.ends_with(".home.arpa")
        || h == "metadata.google.internal"
    {
        return true;
    }
    // Reject single-label hostnames without dots (e.g. "router", "asus", "clova")
    // unless it is a valid bracketed IPv6 literal (checked separately).
    let unbracketed = h.trim_start_matches('[').trim_end_matches(']');
    if let Ok(ip) = unbracketed.parse::<IpAddr>() {
        return !is_public_global_ip(ip);
    }
    // Reject obfuscated integer/hex/octal IPv4 literals (e.g. 2130706433, 0x7f000001, 0177.0.0.1)
    if unbracketed.chars().all(|c| c.is_ascii_digit()) || unbracketed.starts_with("0x") {
        return true;
    }
    let parts: Vec<&str> = unbracketed.split('.').collect();
    if parts.len() <= 4
        && parts.iter().all(|p| {
            !p.is_empty()
                && (p.chars().all(|c| c.is_ascii_digit())
                    || (p.starts_with("0x")
                        && p.len() > 2
                        && p[2..].chars().all(|c| c.is_ascii_hexdigit())))
        })
    {
        return true;
    }
    !h.contains('.')
}

/// Validates URL syntax, scheme, absence of embedded credentials, allowed port,
/// and non-internal hostname BEFORE any DNS lookup or network I/O.
pub fn validate_url(raw: &str, allow_http: bool) -> Result<Uri, String> {
    let trimmed = raw.trim();
    if trimmed.is_empty() || trimmed.len() > 2048 {
        return Err("URL kosong atau terlalu panjang (>2048 B)".into());
    }
    if trimmed.bytes().any(|b| b < 0x20 || b == 0x7f) {
        return Err("URL mengandung karakter kontrol tidak aman".into());
    }
    let uri: Uri = trimmed
        .parse()
        .map_err(|e| format!("URL tidak valid: {}", e))?;
    let scheme = uri
        .scheme_str()
        .ok_or_else(|| "URL harus memiliki scheme https://".to_string())?
        .to_ascii_lowercase();
    match scheme.as_str() {
        "https" => {}
        "http" if allow_http => {}
        _ => {
            return Err(format!(
                "scheme '{}' ditolak (hanya https:// diizinkan)",
                scheme
            ))
        }
    }
    let auth = uri
        .authority()
        .ok_or_else(|| "URL tidak memiliki host".to_string())?;
    if auth.as_str().contains('@') {
        return Err("URL dengan kredensial userinfo (@) ditolak".into());
    }
    if let Some(port) = auth.port_u16() {
        if port != 443 && !(allow_http && port == 80) {
            return Err(format!("port {} ditolak (hanya 443/80)", port));
        }
    }
    let host = auth.host();
    if is_blocked_hostname(host) {
        return Err(format!("host internal/lokal ditolak (SSRF guard): {}", host));
    }
    Ok(uri)
}

/// DNS resolver wrapper for ureq that validates EVERY resolved IP address before
/// handing SocketAddrs to the TCP connector, preventing DNS rebinding and
/// split-horizon SSRF to LAN/loopback/metadata addresses.
#[derive(Debug, Default)]
pub struct SafeResolver {
    inner: DefaultResolver,
}

impl Resolver for SafeResolver {
    fn resolve(
        &self,
        uri: &Uri,
        config: &Config,
        timeout: NextTimeout,
    ) -> Result<ResolvedSocketAddrs, Error> {
        if let Some(host) = uri.host() {
            if is_blocked_hostname(host) {
                return Err(Error::Io(io::Error::new(
                    io::ErrorKind::PermissionDenied,
                    format!("SSRF guard blocked host: {}", host),
                )));
            }
        }
        let addrs = self.inner.resolve(uri, config, timeout)?;
        let mut v4_addrs = Vec::new();
        let mut v6_addrs = Vec::new();
        for &addr in &addrs {
            if !is_public_global_ip(addr.ip()) {
                return Err(Error::Io(io::Error::new(
                    io::ErrorKind::PermissionDenied,
                    format!("SSRF guard blocked non-public IP: {}", addr.ip()),
                )));
            }
            if addr.is_ipv4() {
                v4_addrs.push(addr);
            } else {
                v6_addrs.push(addr);
            }
        }
        // Prefer IPv4 first (faster & avoids stalled IPv6 routes on embedded Wi-Fi/WSL2)
        // and cap to 4 addresses so connect timeouts cannot multiply.
        let mut filtered = self.empty();
        for addr in v4_addrs.into_iter().chain(v6_addrs.into_iter()).take(4) {
            filtered.push(addr);
        }
        if filtered.is_empty() {
            return Err(Error::HostNotFound);
        }
        Ok(filtered)
    }
}

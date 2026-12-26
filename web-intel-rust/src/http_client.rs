use std::fs;
use std::io::Read;
use std::time::{Duration, Instant};

use ureq::http::Uri;
use ureq::tls::{parse_pem, PemItem, RootCerts, TlsConfig, TlsProvider};
use ureq::unversioned::transport::DefaultConnector;
use ureq::Agent;

use crate::ssrf::{validate_url, SafeResolver};

pub const DEFAULT_BROWSER_UA: &str =
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";
pub const WIKIMEDIA_UA: &str =
    "ClovaWebIntel/0.1 (standalone embedded research; https://github.com/bapul-droid/clova-genius)";

#[derive(Debug)]
pub struct FetchedResponse {
    pub final_url: String,
    pub status: u16,
    pub content_type: String,
    pub body: Vec<u8>,
    pub truncated: bool,
    pub redirects: usize,
}

pub fn load_root_certs_from_pem(ca_file: &str) -> Result<(RootCerts, usize), String> {
    let pem = fs::read(ca_file)
        .map_err(|e| format!("gagal membaca CA bundle '{}': {}", ca_file, e))?;
    let mut certs = Vec::new();
    for item in parse_pem(&pem) {
        if let Ok(PemItem::Certificate(cert)) = item {
            certs.push(cert);
        }
    }
    if certs.is_empty() {
        return Err(format!("tidak ada sertifikat PEM valid di '{}'", ca_file));
    }
    let count = certs.len();
    Ok((RootCerts::new_with_certs(&certs), count))
}

pub fn build_safe_agent(timeout_ms: u64, ca_file: Option<&str>) -> Result<(Agent, String), String> {
    let _ = rustls::crypto::CryptoProvider::install_default(rustls_rustcrypto::provider());
    let (root_certs, ca_source) = match ca_file {
        Some(path) if !path.trim().is_empty() => {
            let (rc, count) = load_root_certs_from_pem(path.trim())?;
            (rc, format!("pem:{} ({} certs)", path.trim(), count))
        }
        _ => {
            // Prefer system /etc/ssl/certs/ca-certificates.crt when available (e.g. Clova Hybrid v1.3.1
            // verified 118-cert bundle with ISRG X1/X2 & GTS Root R1-R4), falling back to webpki-roots.
            const SYS_CA: &str = "/etc/ssl/certs/ca-certificates.crt";
            if let Ok((rc, count)) = load_root_certs_from_pem(SYS_CA) {
                (rc, format!("pem:{} ({} certs)", SYS_CA, count))
            } else {
                (RootCerts::WebPki, "webpki-roots".to_string())
            }
        }
    };

    let tls = TlsConfig::builder()
        .provider(TlsProvider::Rustls)
        .root_certs(root_certs)
        .build();

    let per_step = Duration::from_millis(timeout_ms.clamp(1500, 15000));
    let connect_to = Duration::from_millis(timeout_ms.min(3500).max(1000));

    let cfg = Agent::config_builder()
        .timeout_global(Some(per_step))
        .timeout_connect(Some(connect_to))
        .timeout_recv_response(Some(per_step))
        .timeout_recv_body(Some(per_step))
        .max_redirects(0)
        .tls_config(tls)
        .http_status_as_error(false)
        .build();

    let agent = Agent::with_parts(cfg, DefaultConnector::default(), SafeResolver::default());
    Ok((agent, ca_source))
}

fn resolve_redirect_url(current: &Uri, location: &str) -> Result<String, String> {
    let loc = location.trim();
    if loc.is_empty() {
        return Err("header Location kosong".into());
    }
    if loc.starts_with("https://") || loc.starts_with("http://") {
        return Ok(loc.to_string());
    }
    let scheme = current.scheme_str().unwrap_or("https");
    let auth = current
        .authority()
        .ok_or_else(|| "redirect tanpa authority".to_string())?;
    if let Some(rest) = loc.strip_prefix("//") {
        return Ok(format!("{}:{}", scheme, rest));
    }
    if loc.starts_with('/') {
        return Ok(format!("{}://{}{}", scheme, auth, loc));
    }
    let base_path = current.path();
    let dir = match base_path.rfind('/') {
        Some(pos) => &base_path[..=pos],
        None => "/",
    };
    Ok(format!("{}://{}{}{}", scheme, auth, dir, loc))
}

fn is_allowed_text_content_type(ct: &str) -> bool {
    let low = ct.trim().to_ascii_lowercase();
    if low.is_empty() {
        return true;
    }
    low.starts_with("text/")
        || low.contains("json")
        || low.contains("xml")
        || low.contains("rss")
        || low.contains("atom")
        || low.contains("xhtml")
}

/// Fetches a URL with strict SSRF validation on the initial URL and every redirect
/// hop (max 3 hops), strict streaming byte limit, and text content-type enforcement.
pub fn fetch_bounded(
    agent: &Agent,
    raw_url: &str,
    max_bytes: usize,
    user_agent: &str,
    accept_lang: &str,
    allow_http: bool,
    deadline: Instant,
) -> Result<FetchedResponse, String> {
    let mut current_url = raw_url.to_string();
    let max_hops = 3usize;

    for hop in 0..=max_hops {
        if Instant::now() >= deadline {
            return Err("timeout melebihi batas waktu global".into());
        }
        let uri = validate_url(&current_url, allow_http)?;
        let resp = agent
            .get(&current_url)
            .header("User-Agent", user_agent)
            .header("Accept-Language", accept_lang)
            .header("Connection", "close")
            .header("Accept", "text/html,application/xhtml+xml,application/xml,application/json;q=0.9,*/*;q=0.5")
            .call()
            .map_err(|e| format!("HTTPS fetch gagal: {}", e))?;

        let status = resp.status().as_u16();
        if matches!(status, 301 | 302 | 303 | 307 | 308) {
            if hop == max_hops {
                return Err("terlalu banyak redirect (>3 hop)".into());
            }
            let loc = resp
                .headers()
                .get("location")
                .and_then(|v| v.to_str().ok())
                .ok_or_else(|| "redirect tanpa header Location".to_string())?;
            let next = resolve_redirect_url(&uri, loc)?;
            // Re-validate redirect target immediately before next hop (blocks https->http/LAN SSRF)
            validate_url(&next, allow_http)?;
            current_url = next;
            continue;
        }

        let content_type = resp
            .headers()
            .get("content-type")
            .and_then(|v| v.to_str().ok())
            .unwrap_or("")
            .to_string();

        if !is_allowed_text_content_type(&content_type) {
            return Err(format!("tipe konten non-teks ditolak: {}", content_type));
        }

        let cap = max_bytes.clamp(1024, 512 * 1024);
        let mut reader = resp.into_body().into_reader().take((cap + 1) as u64);
        let mut buf = Vec::with_capacity(cap.min(65536));
        reader
            .read_to_end(&mut buf)
            .map_err(|e| format!("gagal membaca respons: {}", e))?;
        let truncated = buf.len() > cap;
        if truncated {
            buf.truncate(cap);
        }

        return Ok(FetchedResponse {
            final_url: current_url,
            status,
            content_type,
            body: buf,
            truncated,
            redirects: hop,
        });
    }

    Err("gagal mengikuti redirect".into())
}

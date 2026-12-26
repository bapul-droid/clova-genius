use std::io::Read;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

use serde::Serialize;
use serde_json::{json, Value};

use crate::decipher::{decipher_signature_cipher, percent_decode};

const WEB_UA: &str = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";
const GENERIC_STREAM_UA: &str = "ClovaGeniusMediaLab/2.0";

#[derive(Debug, Clone, Serialize)]
pub struct SearchItem {
    pub video_id: String,
    pub title: String,
    pub channel: String,
    pub duration_text: String,
    pub duration_sec: u64,
}

#[derive(Debug, Clone, Serialize)]
pub struct StreamCheck {
    pub http_status: u16,
    pub bytes_read: usize,
    pub elapsed_ms: u64,
    pub throughput_kib_s: f64,
    pub container_magic: String,
}

#[derive(Debug, Clone, Serialize)]
pub struct ExtractedAudio {
    pub ok: bool,
    pub video_id: String,
    pub title: String,
    pub channel: String,
    pub duration_sec: u64,
    pub client: String,
    pub itag: u64,
    pub mime: String,
    pub bitrate: u64,
    pub content_length: u64,
    pub cipher_used: bool,
    pub has_n_param: bool,
    pub expire_ts: u64,
    pub ttl_sec: i64,
    pub search_ms: u64,
    pub extract_ms: u64,
    pub url: String,
    pub user_agent: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub stream_check: Option<StreamCheck>,
}

pub fn build_agent() -> ureq::Agent {
    let _ = rustls::crypto::CryptoProvider::install_default(rustls_rustcrypto::provider());
    let tls = ureq::tls::TlsConfig::builder()
        .provider(ureq::tls::TlsProvider::Rustls)
        .root_certs(ureq::tls::RootCerts::WebPki)
        .build();
    let cfg = ureq::Agent::config_builder()
        .timeout_connect(Some(Duration::from_secs(10)))
        .timeout_send_request(Some(Duration::from_secs(10)))
        .timeout_recv_response(Some(Duration::from_secs(20)))
        .tls_config(tls)
        .http_status_as_error(false)
        .build();
    cfg.into()
}

pub fn extract_video_id(input: &str) -> Option<String> {
    let s = input.trim();
    if is_valid_vid(s) {
        return Some(s.to_string());
    }
    if let Some(idx) = s.find("v=") {
        let cand = &s[idx + 2..];
        let cand = cand.split('&').next().unwrap_or("");
        if is_valid_vid(cand) {
            return Some(cand.to_string());
        }
    }
    for prefix in ["youtu.be/", "/shorts/", "/embed/", "/live/"] {
        if let Some(idx) = s.find(prefix) {
            let cand = &s[idx + prefix.len()..];
            let cand = cand.split(['?', '&', '/']).next().unwrap_or("");
            if is_valid_vid(cand) {
                return Some(cand.to_string());
            }
        }
    }
    None
}

fn is_valid_vid(s: &str) -> bool {
    s.len() == 11 && s.bytes().all(|b| b.is_ascii_alphanumeric() || b == b'-' || b == b'_')
}

pub fn fetch_visitor_data(agent: &ureq::Agent) -> Option<String> {
    let mut resp = agent
        .get("https://www.youtube.com/sw.js_data")
        .header("User-Agent", WEB_UA)
        .call()
        .ok()?;
    if resp.status().as_u16() != 200 {
        return None;
    }
    let body = resp.body_mut().read_to_string().ok()?;
    // Look for quoted token starting with "Cg" (YouTube visitorData protobuf prefix)
    let bytes = body.as_bytes();
    let mut i = 0;
    while i + 16 < bytes.len() {
        if bytes[i] == b'"' && bytes[i + 1] == b'C' && bytes[i + 2] == b'g' {
            let start = i + 1;
            let mut end = start + 2;
            while end < bytes.len() && bytes[end] != b'"' {
                end += 1;
            }
            let cand = &body[start..end];
            if cand.len() >= 16
                && cand.len() <= 512
                && cand.bytes().all(|b| b.is_ascii_alphanumeric() || matches!(b, b'_' | b'-' | b'%'))
            {
                return Some(cand.to_string());
            }
            i = end;
        }
        i += 1;
    }
    None
}

pub fn search(agent: &ureq::Agent, query: &str, limit: usize) -> Result<Vec<SearchItem>, String> {
    let payload = json!({
        "context": {
            "client": {
                "clientName": "WEB",
                "clientVersion": "2.20261201.00.00",
                "hl": "id",
                "gl": "ID"
            }
        },
        "query": query
    });
    let mut resp = agent
        .post("https://www.youtube.com/youtubei/v1/search?prettyPrint=false")
        .header("Content-Type", "application/json")
        .header("User-Agent", WEB_UA)
        .send(payload.to_string())
        .map_err(|e| format!("search request failed: {}", e))?;
    if resp.status().as_u16() != 200 {
        return Err(format!("search HTTP {}", resp.status().as_u16()));
    }
    let text = resp
        .body_mut()
        .read_to_string()
        .map_err(|e| format!("search read failed: {}", e))?;
    let val: Value = serde_json::from_str(&text).map_err(|e| format!("search JSON parse: {}", e))?;
    let mut out = Vec::new();
    collect_video_renderers(&val, &mut out, limit.max(1));
    if out.is_empty() {
        return Err(format!("no YouTube results found for '{}'", query));
    }
    Ok(out)
}

fn collect_video_renderers(v: &Value, out: &mut Vec<SearchItem>, limit: usize) {
    if out.len() >= limit {
        return;
    }
    match v {
        Value::Object(map) => {
            if let Some(vr) = map.get("videoRenderer").and_then(|x| x.as_object()) {
                if let Some(vid) = vr.get("videoId").and_then(|x| x.as_str()) {
                    if is_valid_vid(vid) && !out.iter().any(|x| x.video_id == vid) {
                        let title = extract_runs_text(vr.get("title"));
                        let channel = extract_runs_text(vr.get("ownerText"))
                            .if_empty_then(|| extract_runs_text(vr.get("longBylineText")));
                        let dur_text = vr
                            .get("lengthText")
                            .and_then(|x| x.get("simpleText"))
                            .and_then(|x| x.as_str())
                            .unwrap_or("")
                            .to_string();
                        let dur_sec = parse_duration_text(&dur_text);
                        // Skip livestreams (no lengthText) when picking songs
                        if !title.is_empty() && dur_sec > 0 {
                            out.push(SearchItem {
                                video_id: vid.to_string(),
                                title,
                                channel,
                                duration_text: dur_text,
                                duration_sec: dur_sec,
                            });
                        }
                    }
                }
            }
            for val in map.values() {
                collect_video_renderers(val, out, limit);
                if out.len() >= limit {
                    return;
                }
            }
        }
        Value::Array(arr) => {
            for val in arr {
                collect_video_renderers(val, out, limit);
                if out.len() >= limit {
                    return;
                }
            }
        }
        _ => {}
    }
}

trait StrExt {
    fn if_empty_then<F: FnOnce() -> String>(self, f: F) -> String;
}
impl StrExt for String {
    fn if_empty_then<F: FnOnce() -> String>(self, f: F) -> String {
        if self.is_empty() { f() } else { self }
    }
}

fn extract_runs_text(v: Option<&Value>) -> String {
    let Some(v) = v else { return String::new() };
    if let Some(s) = v.get("simpleText").and_then(|x| x.as_str()) {
        return s.to_string();
    }
    let mut out = String::new();
    if let Some(runs) = v.get("runs").and_then(|x| x.as_array()) {
        for r in runs {
            if let Some(t) = r.get("text").and_then(|x| x.as_str()) {
                out.push_str(t);
            }
        }
    }
    out
}

fn parse_duration_text(s: &str) -> u64 {
    let mut total = 0u64;
    let mut count = 0usize;
    for part in s.trim().split([':', '.']) {
        if let Ok(n) = part.parse::<u64>() {
            total = total * 60 + n;
            count += 1;
        } else {
            return 0;
        }
    }
    if count >= 2 { total } else { 0 }
}

struct ClientSpec {
    label: &'static str,
    client_name: &'static str,
    client_version: &'static str,
    client_id: &'static str,
    user_agent: &'static str,
    device_make: Option<&'static str>,
    device_model: Option<&'static str>,
    os_name: Option<&'static str>,
    os_version: Option<&'static str>,
    android_sdk: Option<u32>,
}

const CLIENT_VISIONOS: ClientSpec = ClientSpec {
    label: "VISIONOS",
    client_name: "VISIONOS",
    client_version: "0.1",
    client_id: "101",
    user_agent: "com.google.ios.youtube/0.1 (RealityDevice14,1; U; CPU OS 17_0 like Mac OS X;)",
    device_make: Some("Apple"),
    device_model: Some("RealityDevice14,1"),
    os_name: Some("visionOS"),
    os_version: Some("1.3.21O771"),
    android_sdk: None,
};

const CLIENT_IOS: ClientSpec = ClientSpec {
    label: "IOS",
    client_name: "IOS",
    client_version: "20.10.4",
    client_id: "5",
    user_agent: "com.google.ios.youtube/20.10.4 (iPhone16,2; U; CPU iOS 18_3_2 like Mac OS X;)",
    device_make: Some("Apple"),
    device_model: Some("iPhone16,2"),
    os_name: Some("iPhone"),
    os_version: Some("18.3.2.22D82"),
    android_sdk: None,
};

const CLIENT_ANDROID: ClientSpec = ClientSpec {
    label: "ANDROID",
    client_name: "ANDROID",
    client_version: "20.10.38",
    client_id: "3",
    user_agent: "com.google.android.youtube/20.10.38 (Linux; U; Android 14) gzip",
    device_make: None,
    device_model: None,
    os_name: Some("Android"),
    os_version: Some("14"),
    android_sdk: Some(34),
};

pub fn extract_audio(
    agent: &ureq::Agent,
    video_id: &str,
    client_mode: &str,
    search_ms: u64,
) -> Result<ExtractedAudio, String> {
    let t0 = Instant::now();
    let visitor = fetch_visitor_data(agent);

    let chain: Vec<&ClientSpec> = match client_mode {
        "visionos" => vec![&CLIENT_VISIONOS],
        "ios" => vec![&CLIENT_IOS],
        "android" => vec![&CLIENT_ANDROID],
        _ => vec![&CLIENT_VISIONOS, &CLIENT_IOS, &CLIENT_ANDROID],
    };

    let mut errors = Vec::new();
    for spec in chain {
        let mut attempt_vis = visitor.clone();
        for attempt in 0..2 {
            match try_player_client(agent, video_id, spec, attempt_vis.as_deref(), search_ms, t0) {
                Ok(res) => return Ok(res),
                Err(e) => {
                    errors.push(format!("{}#{}: {}", spec.label, attempt + 1, e));
                    if spec.label == "VISIONOS" && attempt == 0 {
                        attempt_vis = fetch_visitor_data(agent);
                        continue;
                    }
                    break;
                }
            }
        }
    }
    Err(format!("all InnerTube clients failed: {}", errors.join(" | ")))
}

fn try_player_client(
    agent: &ureq::Agent,
    video_id: &str,
    spec: &ClientSpec,
    visitor: Option<&str>,
    search_ms: u64,
    t0: Instant,
) -> Result<ExtractedAudio, String> {
    let mut client_obj = serde_json::Map::new();
    client_obj.insert("clientName".into(), json!(spec.client_name));
    client_obj.insert("clientVersion".into(), json!(spec.client_version));
    client_obj.insert("hl".into(), json!("id"));
    client_obj.insert("gl".into(), json!("ID"));
    if let Some(v) = spec.device_make {
        client_obj.insert("deviceMake".into(), json!(v));
    }
    if let Some(v) = spec.device_model {
        client_obj.insert("deviceModel".into(), json!(v));
    }
    if let Some(v) = spec.os_name {
        client_obj.insert("osName".into(), json!(v));
    }
    if let Some(v) = spec.os_version {
        client_obj.insert("osVersion".into(), json!(v));
    }
    if let Some(v) = spec.android_sdk {
        client_obj.insert("androidSdkVersion".into(), json!(v));
    }
    if let Some(vis) = visitor {
        client_obj.insert("visitorData".into(), json!(vis));
    }

    let payload = json!({
        "context": { "client": Value::Object(client_obj) },
        "videoId": video_id,
        "contentCheckOk": true,
        "racyCheckOk": true
    });

    let mut req = agent
        .post("https://www.youtube.com/youtubei/v1/player?prettyPrint=false")
        .header("Content-Type", "application/json")
        .header("User-Agent", spec.user_agent)
        .header("X-YouTube-Client-Name", spec.client_id)
        .header("X-YouTube-Client-Version", spec.client_version);
    if let Some(vis) = visitor {
        req = req.header("X-Goog-Visitor-Id", vis);
    }

    let mut resp = req
        .send(payload.to_string())
        .map_err(|e| format!("HTTP send err: {}", e))?;
    if resp.status().as_u16() != 200 {
        return Err(format!("HTTP {}", resp.status().as_u16()));
    }
    let body = resp
        .body_mut()
        .read_to_string()
        .map_err(|e| format!("read err: {}", e))?;
    let val: Value = serde_json::from_str(&body).map_err(|e| format!("JSON parse: {}", e))?;

    let status = val
        .pointer("/playabilityStatus/status")
        .and_then(|x| x.as_str())
        .unwrap_or("UNKNOWN");
    if status != "OK" {
        let reason = val
            .pointer("/playabilityStatus/reason")
            .and_then(|x| x.as_str())
            .unwrap_or("");
        return Err(format!("playability={} ({})", status, reason));
    }

    let formats = val
        .pointer("/streamingData/adaptiveFormats")
        .and_then(|x| x.as_array())
        .ok_or_else(|| "missing adaptiveFormats".to_string())?;

    let picked = select_best_audio(formats).ok_or_else(|| "no audio format found".to_string())?;
    let itag = picked.get("itag").and_then(|x| x.as_u64()).unwrap_or(0);
    let mime = picked
        .get("mimeType")
        .and_then(|x| x.as_str())
        .unwrap_or("")
        .to_string();
    let bitrate = picked.get("bitrate").and_then(|x| x.as_u64()).unwrap_or(0);
    let content_length = picked
        .get("contentLength")
        .and_then(|x| x.as_str())
        .and_then(|s| s.parse::<u64>().ok())
        .unwrap_or(0);

    let (url, cipher_used) = if let Some(u) = picked.get("url").and_then(|x| x.as_str()) {
        (u.to_string(), false)
    } else if let Some(sc) = picked
        .get("signatureCipher")
        .or_else(|| picked.get("cipher"))
        .and_then(|x| x.as_str())
    {
        let player_js = fetch_player_js(agent, video_id)?;
        let decoded = decipher_signature_cipher(sc, &player_js)?;
        (decoded, true)
    } else {
        return Err("selected audio format has neither url nor signatureCipher".to_string());
    };

    let (expire_ts, has_n_param) = parse_url_meta(&url);
    let now = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_secs())
        .unwrap_or(0);
    let ttl_sec = if expire_ts > 0 {
        expire_ts as i64 - now as i64
    } else {
        0
    };

    let title = val
        .pointer("/videoDetails/title")
        .and_then(|x| x.as_str())
        .unwrap_or("")
        .to_string();
    let channel = val
        .pointer("/videoDetails/author")
        .and_then(|x| x.as_str())
        .unwrap_or("")
        .to_string();
    let duration_sec = val
        .pointer("/videoDetails/lengthSeconds")
        .and_then(|x| x.as_str())
        .and_then(|s| s.parse::<u64>().ok())
        .unwrap_or(0);

    Ok(ExtractedAudio {
        ok: true,
        video_id: video_id.to_string(),
        title,
        channel,
        duration_sec,
        client: spec.label.to_string(),
        itag,
        mime,
        bitrate,
        content_length,
        cipher_used,
        has_n_param,
        expire_ts,
        ttl_sec,
        search_ms,
        extract_ms: t0.elapsed().as_millis() as u64,
        url,
        user_agent: GENERIC_STREAM_UA.to_string(),
        stream_check: None,
    })
}

fn select_best_audio(formats: &[Value]) -> Option<&Value> {
    let audio: Vec<&Value> = formats
        .iter()
        .filter(|f| {
            f.get("mimeType")
                .and_then(|x| x.as_str())
                .map(|m| m.starts_with("audio/"))
                .unwrap_or(false)
                && (f.get("url").is_some()
                    || f.get("signatureCipher").is_some()
                    || f.get("cipher").is_some())
        })
        .collect();
    if audio.is_empty() {
        return None;
    }
    // Prefer direct itag 140 (AAC-LC 128k M4A — lowest CPU decode on ARM64 & 100% ffmpeg-pipe compatible),
    // then Opus 251/250/249, then AAC 139, then highest bitrate audio.
    for preferred in [140u64, 251, 250, 249, 139] {
        if let Some(f) = audio.iter().find(|f| f.get("itag").and_then(|x| x.as_u64()) == Some(preferred)) {
            return Some(*f);
        }
    }
    audio
        .into_iter()
        .max_by_key(|f| f.get("bitrate").and_then(|x| x.as_u64()).unwrap_or(0))
}

fn fetch_player_js(agent: &ureq::Agent, video_id: &str) -> Result<String, String> {
    let watch_url = format!("https://www.youtube.com/watch?v={}", video_id);
    let mut resp = agent
        .get(&watch_url)
        .header("User-Agent", WEB_UA)
        .call()
        .map_err(|e| format!("watch page fetch failed: {}", e))?;
    let html = resp
        .body_mut()
        .read_to_string()
        .map_err(|e| format!("watch page read failed: {}", e))?;
    let marker = r#""jsUrl":""#;
    let pos = html
        .find(marker)
        .ok_or_else(|| "jsUrl not found in watch page".to_string())?;
    let rest = &html[pos + marker.len()..];
    let end = rest
        .find('"')
        .ok_or_else(|| "unterminated jsUrl".to_string())?;
    let js_path = rest[..end].replace("\\/", "/");
    let full_url = if js_path.starts_with("http") {
        js_path
    } else {
        format!("https://www.youtube.com{}", js_path)
    };
    let mut js_resp = agent
        .get(&full_url)
        .header("User-Agent", WEB_UA)
        .call()
        .map_err(|e| format!("base.js fetch failed: {}", e))?;
    js_resp
        .body_mut()
        .read_to_string()
        .map_err(|e| format!("base.js read failed: {}", e))
}

fn parse_url_meta(url: &str) -> (u64, bool) {
    let mut expire = 0u64;
    let mut has_n = false;
    if let Some((_, q)) = url.split_once('?') {
        for pair in q.split('&') {
            if let Some((k, v)) = pair.split_once('=') {
                if k == "expire" {
                    expire = percent_decode(v).parse::<u64>().unwrap_or(0);
                } else if k == "n" && !v.is_empty() {
                    has_n = true;
                }
            }
        }
    }
    (expire, has_n)
}

pub fn verify_stream(agent: &ureq::Agent, url: &str, target_bytes: usize) -> Result<StreamCheck, String> {
    let t0 = Instant::now();
    let mut resp = agent
        .get(url)
        .header("User-Agent", GENERIC_STREAM_UA)
        .call()
        .map_err(|e| format!("stream GET failed: {}", e))?;
    let status = resp.status().as_u16();
    if status != 200 && status != 206 {
        return Err(format!("stream HTTP {}", status));
    }
    let mut reader = resp.body_mut().as_reader();
    let mut buf = [0u8; 32768];
    let mut total = 0usize;
    let mut head = Vec::with_capacity(16);
    while total < target_bytes {
        let want = (target_bytes - total).min(buf.len());
        let n = reader
            .read(&mut buf[..want])
            .map_err(|e| format!("stream read err at {}B: {}", total, e))?;
        if n == 0 {
            break;
        }
        if head.len() < 16 {
            let take = (16 - head.len()).min(n);
            head.extend_from_slice(&buf[..take]);
        }
        total += n;
    }
    let elapsed_ms = t0.elapsed().as_millis() as u64;
    let secs = (elapsed_ms as f64 / 1000.0).max(0.001);
    let throughput = (total as f64 / 1024.0) / secs;
    let magic = if head.len() >= 8 && &head[4..8] == b"ftyp" {
        "mp4/ftyp".to_string()
    } else if head.len() >= 4 && head[0..4] == [0x1a, 0x45, 0xdf, 0xa3] {
        "webm/ebml".to_string()
    } else {
        format!("hex:{:02x?}", &head[..head.len().min(8)])
    };
    Ok(StreamCheck {
        http_status: status,
        bytes_read: total,
        elapsed_ms,
        throughput_kib_s: (throughput * 10.0).round() / 10.0,
        container_magic: magic,
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn test_duration_parse_id_and_en() {
        assert_eq!(parse_duration_text("4.12"), 252);
        assert_eq!(parse_duration_text("4:12"), 252);
        assert_eq!(parse_duration_text("1:02:03"), 3723);
        assert_eq!(parse_duration_text("1.02.03"), 3723);
        assert_eq!(parse_duration_text(""), 0);
    }
}

use std::collections::HashSet;
use std::time::Instant;

use serde::Serialize;
use serde_json::Value;
use ureq::Agent;

use crate::http_client::{fetch_bounded, DEFAULT_BROWSER_UA, WIKIMEDIA_UA};
use crate::sanitize::{clean_snippet, decode_html_entities, detect_prompt_injection_markers};

#[derive(Debug, Clone, Serialize)]
pub struct SearchResult {
    pub title: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub url: String,
    pub snippet: String,
    pub source: String,
    pub provider: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub published: Option<String>,
    pub readable_direct: bool,
}

#[derive(Debug, Clone, Serialize)]
pub struct ProviderDiag {
    pub provider: String,
    pub ok: bool,
    pub elapsed_ms: u64,
    pub raw_items: usize,
    pub kept_items: usize,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub note: Option<String>,
}

#[derive(Debug, Clone, Serialize)]
pub struct SearchOutcome {
    pub query: String,
    pub normalized_query: String,
    pub results: Vec<SearchResult>,
    pub providers: Vec<ProviderDiag>,
    pub injection_flags: Vec<String>,
}

pub fn url_encode(s: &str) -> String {
    let mut out = String::with_capacity(s.len() * 2);
    for b in s.bytes() {
        match b {
            b'A'..=b'Z' | b'a'..=b'z' | b'0'..=b'9' | b'-' | b'_' | b'.' | b'~' => {
                out.push(b as char);
            }
            b' ' => out.push('+'),
            _ => {
                let hex = b"0123456789ABCDEF";
                out.push('%');
                out.push(hex[(b >> 4) as usize] as char);
                out.push(hex[(b & 0x0f) as usize] as char);
            }
        }
    }
    out
}

/// Strips Indonesian conversational question prefixes ("apa itu", "siapa", "jelaskan")
/// so keyword search engines do not misinterpret "apa" as an acronym (e.g. APA).
pub fn normalize_indonesian_query(raw: &str) -> String {
    let mut s = raw
        .trim()
        .trim_end_matches(|c: char| matches!(c, '?' | '!' | '.' | ','))
        .to_string();
    let prefixes = [
        "tolong ",
        "coba ",
        "carikan info tentang ",
        "carikan informasi tentang ",
        "cari info tentang ",
        "cari informasi tentang ",
        "jelaskan apa itu ",
        "apa itu ",
        "apakah itu ",
        "apa arti ",
        "arti kata ",
        "pengertian dari ",
        "pengertian ",
        "siapa itu ",
        "siapakah ",
        "siapa ",
        "jelaskan tentang ",
        "jelaskan ",
        "ceritakan tentang ",
        "ceritakan ",
        "info tentang ",
        "informasi tentang ",
    ];
    loop {
        let low = s.to_ascii_lowercase();
        let mut matched = false;
        for p in prefixes {
            if low.starts_with(p) {
                let rest = s[p.len()..].trim();
                if !rest.is_empty() {
                    s = rest.to_string();
                    matched = true;
                    break;
                }
            }
        }
        if !matched {
            break;
        }
    }
    s.split_whitespace().collect::<Vec<_>>().join(" ")
}

/// Detects queries asking for recent news or live/today updates.
pub fn is_news_recency_query(raw: &str) -> bool {
    let low = raw.to_ascii_lowercase();
    for kw in [
        "berita", "kabar", "headline", "breaking", "terbaru", "terkini",
        "hari ini", "minggu ini", "pekan ini", "7 hari", "bulan ini",
        "sekarang", "news", "latest", "today", "this week", "past week",
    ] {
        if low.contains(kw) {
            return true;
        }
    }
    false
}

/// Detects queries explicitly asking for news headlines/articles (as opposed to live price/rate lookups).
pub fn is_pure_news_query(raw: &str) -> bool {
    let low = raw.to_ascii_lowercase();
    for kw in ["berita", "kabar", "headline", "breaking", "news"] {
        if low.contains(kw) {
            return true;
        }
    }
    false
}

/// Selects Google News `when:` fallback windows strictly from the user's explicit
/// time phrasing rather than hardcoding a single window for all queries.
pub fn choose_freshness_windows(raw: &str) -> Vec<&'static str> {
    let low = raw.to_ascii_lowercase();
    // Respect explicit historical year references (e.g. 2020..2025) without forcing recency.
    for tok in low.split(|c: char| !c.is_ascii_alphanumeric()) {
        if tok.len() == 4 {
            if let Ok(yr) = tok.parse::<u32>() {
                if (1990..=2025).contains(&yr) {
                    return Vec::new();
                }
            }
        }
    }
    if low.contains("hari ini")
        || low.contains("today")
        || low.contains("breaking")
        || low.contains("terkini")
        || low.contains("saat ini")
    {
        return vec!["when:1d", "when:3d", "when:7d"];
    }
    if low.contains("7 hari")
        || low.contains("tujuh hari")
        || low.contains("minggu ini")
        || low.contains("pekan ini")
        || low.contains("seminggu")
        || low.contains("sepekan")
        || low.contains("this week")
        || low.contains("past week")
    {
        return vec!["when:7d", "when:14d"];
    }
    if low.contains("30 hari")
        || low.contains("bulan ini")
        || low.contains("sebulan")
        || low.contains("this month")
    {
        return vec!["when:30d"];
    }
    vec!["when:7d"]
}

/// Strips Indonesian/English news-recency boilerplate and explicit window phrases
/// so Google News searches the actual topic cleanly.
pub fn clean_news_topic(norm: &str) -> String {
    let mut s = norm.to_string();
    for phrase in [
        "7 hari terakhir",
        "tujuh hari terakhir",
        "30 hari terakhir",
        "hari ini",
        "minggu ini",
        "pekan ini",
        "bulan ini",
        "saat ini",
        "this week",
        "past week",
        "this month",
    ] {
        let low = s.to_ascii_lowercase();
        if let Some(pos) = low.find(phrase) {
            let mut next = String::with_capacity(s.len());
            next.push_str(&s[..pos]);
            next.push(' ');
            next.push_str(&s[pos + phrase.len()..]);
            s = next;
        }
    }
    let drop = [
        "berita", "kabar", "headline", "breaking", "terbaru", "terkini",
        "terupdate", "update", "terakhir", "sekarang", "seminggu", "sepekan", "sebulan",
        "news", "latest", "today", "top", "tentang", "soal",
    ];
    let kept: Vec<&str> = s
        .split_whitespace()
        .filter(|w| {
            let clean = w.trim_matches(|c: char| !c.is_alphanumeric()).to_ascii_lowercase();
            !clean.is_empty() && !drop.contains(&clean.as_str())
        })
        .collect();
    if kept.is_empty() {
        "indonesia".to_string()
    } else {
        kept.join(" ")
    }
}

/// Expands bare generic single-word tech news queries ("teknologi"/"tech") so Google News
/// focuses on actual tech/AI/gadget reporting rather than generic press releases.
pub fn build_news_search_query(topic: &str, window: Option<&str>) -> String {
    let base = match topic.trim().to_ascii_lowercase().as_str() {
        "teknologi" | "tekno" => "teknologi OR gadget OR AI".to_string(),
        "tech" | "technology" => "technology OR AI OR gadget".to_string(),
        _ => topic.trim().to_string(),
    };
    match window {
        Some(w) if !w.is_empty() => format!("{} {}", base, w),
        _ => base,
    }
}

/// Parses RFC-2822 RSS `pubDate` (e.g. "Mon, 21 Dec 2026 09:40:48 GMT" or "+0700")
/// into approximate UTC epoch seconds using pure stdlib (zero extra dependencies).
pub fn parse_rfc2822_epoch(s: &str) -> Option<i64> {
    let body = s.split_once(',').map(|(_, r)| r).unwrap_or(s).trim();
    let parts: Vec<&str> = body.split_whitespace().collect();
    if parts.len() < 4 {
        return None;
    }
    let day: i64 = parts[0].parse().ok()?;
    let month: i64 = match parts[1].to_ascii_lowercase().as_str() {
        "jan" => 1, "feb" => 2, "mar" => 3, "apr" => 4,
        "may" | "mei" => 5, "jun" => 6, "jul" => 7, "aug" | "agu" => 8,
        "sep" => 9, "oct" | "okt" => 10, "nov" => 11, "dec" | "des" => 12,
        _ => return None,
    };
    let year: i64 = parts[2].parse().ok()?;
    let hms: Vec<&str> = parts[3].split(':').collect();
    if hms.len() < 2 {
        return None;
    }
    let hour: i64 = hms[0].parse().ok()?;
    let min: i64 = hms[1].parse().ok()?;
    let sec: i64 = hms.get(2).and_then(|v| v.parse().ok()).unwrap_or(0);

    // Howard Hinnant civil-to-days from 1970-01-01
    let y = year - if month <= 2 { 1 } else { 0 };
    let era = if y >= 0 { y } else { y - 399 } / 400;
    let yoe = y - era * 400;
    let doy = (153 * (month + if month > 2 { -3 } else { 9 }) + 2) / 5 + day - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    let days = era * 146097 + doe - 719468;
    let mut epoch = days * 86400 + hour * 3600 + min * 60 + sec;

    if let Some(tz) = parts.get(4) {
        if tz.len() == 5 && (tz.starts_with('+') || tz.starts_with('-')) {
            if let (Ok(tzh), Ok(tzm)) = (tz[1..3].parse::<i64>(), tz[3..5].parse::<i64>()) {
                let offset = (tzh * 3600) + (tzm * 60);
                if tz.starts_with('+') {
                    epoch -= offset;
                } else {
                    epoch += offset;
                }
            }
        }
    }
    Some(epoch)
}

pub fn sort_results_newest_first(items: &mut [SearchResult]) {
    items.sort_by(|a, b| {
        let ta = a.published.as_deref().and_then(parse_rfc2822_epoch).unwrap_or(i64::MIN);
        let tb = b.published.as_deref().and_then(parse_rfc2822_epoch).unwrap_or(i64::MIN);
        tb.cmp(&ta)
    });
}

pub fn extract_keywords(q: &str) -> Vec<String> {
    let stopwords = [
        "apa", "itu", "yang", "dan", "di", "ke", "dari", "untuk", "pada", "dengan", "atau",
        "adalah", "ini", "tersebut", "dalam", "tentang", "hari", "sekarang", "saat", "terbaru",
        "the", "what", "is", "are", "of", "in", "to", "for", "and", "a", "an",
    ];
    let mut kws = Vec::new();
    for raw_tok in q.split(|c: char| !c.is_alphanumeric()) {
        let tok = raw_tok.to_ascii_lowercase();
        if tok.len() < 3 || stopwords.contains(&tok.as_str()) {
            continue;
        }
        if !kws.contains(&tok) {
            kws.push(tok);
        }
    }
    if kws.is_empty() {
        for raw_tok in q.split(|c: char| !c.is_alphanumeric()) {
            let tok = raw_tok.to_ascii_lowercase();
            if tok.len() >= 2 && !kws.contains(&tok) {
                kws.push(tok);
            }
        }
    }
    kws
}

/// Strict anti-poisoning lexical gate (especially critical for Bing RSS, which
/// returns HTTP 200 with unrelated decoy pages on certain queries).
pub fn passes_relevance_gate(keywords: &[String], title: &str, snippet: &str, url: &str) -> bool {
    if keywords.is_empty() {
        return true;
    }
    let hay = format!("{} {} {}", title, snippet, url).to_ascii_lowercase();
    let matched = keywords.iter().filter(|k| hay.contains(k.as_str())).count();
    if keywords.len() == 1 {
        matched >= 1
    } else if keywords.len() == 2 {
        // At least 1 keyword must match in title/snippet (not only generic domain)
        let text_hay = format!("{} {}", title, snippet).to_ascii_lowercase();
        let text_matched = keywords.iter().filter(|k| text_hay.contains(k.as_str())).count();
        text_matched >= 1
    } else {
        // Require >= half of significant keywords (rounded down, min 2)
        let need = (keywords.len() / 2).max(2);
        matched >= need
    }
}

pub fn parse_wikipedia_search_json(
    lang: &str,
    raw: &[u8],
    limit: usize,
) -> Result<Vec<SearchResult>, String> {
    let val: Value =
        serde_json::from_slice(raw).map_err(|e| format!("JSON Wikipedia tidak valid: {}", e))?;
    let arr = match val["query"]["search"].as_array() {
        Some(a) => a,
        None => return Ok(Vec::new()),
    };
    let mut out = Vec::new();
    for item in arr.iter().take(limit) {
        let title = item["title"].as_str().unwrap_or("").trim();
        if title.is_empty() {
            continue;
        }
        let snippet = clean_snippet(item["snippet"].as_str().unwrap_or(""), 220);
        let slug = url_encode(&title.replace(' ', "_"));
        let url = format!("https://{}.wikipedia.org/wiki/{}", lang, slug);
        out.push(SearchResult {
            title: clean_snippet(title, 120),
            url,
            snippet,
            source: format!("Wikipedia {}", lang.to_ascii_uppercase()),
            provider: format!("wikipedia_{}", lang),
            published: None,
            readable_direct: true,
        });
    }
    Ok(out)
}

fn extract_xml_tag(block: &str, tag: &str) -> Option<String> {
    let open = format!("<{}", tag);
    let close = format!("</{}>", tag);
    let start_idx = block.find(&open)?;
    let after_open = &block[start_idx + open.len()..];
    let gt = after_open.find('>')?;
    let content_start = start_idx + open.len() + gt + 1;
    let end_rel = block[content_start..].find(&close)?;
    let mut inner = block[content_start..content_start + end_rel].trim();
    if let Some(rest) = inner.strip_prefix("<![CDATA[") {
        if let Some(cdata) = rest.strip_suffix("]]>") {
            inner = cdata.trim();
        }
    }
    Some(decode_html_entities(inner))
}

fn extract_host_display(url: &str) -> String {
    let rest = url
        .strip_prefix("https://")
        .or_else(|| url.strip_prefix("http://"))
        .unwrap_or(url);
    rest.split('/').next().unwrap_or("").to_string()
}

/// Parses complete `<item>...</item>` blocks from an RSS XML stream, gracefully
/// ignoring any trailing truncated item caused by the RAM-safe byte cap.
pub fn parse_rss_items(raw_xml: &str, provider: &str, limit: usize) -> Vec<SearchResult> {
    let mut out = Vec::new();
    let mut pos = 0usize;
    let readable_direct = provider != "google_news_rss";

    while out.len() < limit {
        let Some(rel_start) = raw_xml[pos..].find("<item>") else {
            break;
        };
        let item_start = pos + rel_start + 6;
        let Some(rel_end) = raw_xml[item_start..].find("</item>") else {
            // Trailing partial item due to byte limit: stop cleanly.
            break;
        };
        let block = &raw_xml[item_start..item_start + rel_end];
        pos = item_start + rel_end + 7;

        let title = match extract_xml_tag(block, "title") {
            Some(t) if !t.trim().is_empty() => clean_snippet(&t, 140),
            _ => continue,
        };
        let link = match extract_xml_tag(block, "link") {
            Some(l) if l.starts_with("https://") || l.starts_with("http://") => l.trim().to_string(),
            _ => continue,
        };
        let desc_raw = extract_xml_tag(block, "description").unwrap_or_default();
        let snippet = clean_snippet(&desc_raw, 220);
        let pub_date = extract_xml_tag(block, "pubDate").filter(|s| !s.is_empty());
        let source = extract_xml_tag(block, "source")
            .filter(|s| !s.is_empty())
            .unwrap_or_else(|| extract_host_display(&link));

        let final_url = if readable_direct { link } else { String::new() };
        out.push(SearchResult {
            title,
            url: final_url,
            snippet,
            source,
            provider: provider.to_string(),
            published: pub_date,
            readable_direct,
        });
    }
    out
}

pub fn search_wikipedia(
    agent: &Agent,
    query: &str,
    lang: &str,
    limit: usize,
    deadline: Instant,
) -> (Vec<SearchResult>, ProviderDiag) {
    let t0 = Instant::now();
    let lang_code = if lang.eq_ignore_ascii_case("en") { "en" } else { "id" };
    let url = format!(
        "https://{}.wikipedia.org/w/api.php?action=query&list=search&srsearch={}&srlimit={}&format=json&utf8=1",
        lang_code,
        url_encode(query),
        limit.clamp(1, 5)
    );
    let prov = format!("wikipedia_{}", lang_code);
    match fetch_bounded(agent, &url, 48 * 1024, WIKIMEDIA_UA, "id-ID,id;q=0.9,en;q=0.8", false, deadline) {
        Ok(resp) if resp.status == 200 => match parse_wikipedia_search_json(lang_code, &resp.body, limit) {
            Ok(items) => {
                let n = items.len();
                (
                    items,
                    ProviderDiag {
                        provider: prov,
                        ok: true,
                        elapsed_ms: t0.elapsed().as_millis() as u64,
                        raw_items: n,
                        kept_items: n,
                        note: None,
                    },
                )
            }
            Err(e) => (
                Vec::new(),
                ProviderDiag {
                    provider: prov,
                    ok: false,
                    elapsed_ms: t0.elapsed().as_millis() as u64,
                    raw_items: 0,
                    kept_items: 0,
                    note: Some(e),
                },
            ),
        },
        Ok(resp) => (
            Vec::new(),
            ProviderDiag {
                provider: prov,
                ok: false,
                elapsed_ms: t0.elapsed().as_millis() as u64,
                raw_items: 0,
                kept_items: 0,
                note: Some(format!("HTTP {}", resp.status)),
            },
        ),
        Err(e) => (
            Vec::new(),
            ProviderDiag {
                provider: prov,
                ok: false,
                elapsed_ms: t0.elapsed().as_millis() as u64,
                raw_items: 0,
                kept_items: 0,
                note: Some(e),
            },
        ),
    }
}

pub fn search_bing_rss(
    agent: &Agent,
    query: &str,
    keywords: &[String],
    lang: &str,
    limit: usize,
    deadline: Instant,
) -> (Vec<SearchResult>, ProviderDiag) {
    let t0 = Instant::now();
    let (setlang, cc, mkt) = if lang.eq_ignore_ascii_case("en") {
        ("en", "US", "en-US")
    } else {
        ("id", "ID", "id-ID")
    };
    let url = format!(
        "https://www.bing.com/search?q={}&format=rss&setlang={}&cc={}&mkt={}",
        url_encode(query),
        setlang,
        cc,
        mkt
    );
    match fetch_bounded(agent, &url, 48 * 1024, DEFAULT_BROWSER_UA, "id-ID,id;q=0.9,en;q=0.8", false, deadline) {
        Ok(resp) if resp.status == 200 => {
            let xml = String::from_utf8_lossy(&resp.body);
            let parsed = parse_rss_items(&xml, "bing_rss", 10);
            let raw_n = parsed.len();
            let kept: Vec<SearchResult> = parsed
                .into_iter()
                .filter(|it| passes_relevance_gate(keywords, &it.title, &it.snippet, &it.url))
                .take(limit)
                .collect();
            let kept_n = kept.len();
            let note = if raw_n > 0 && kept_n == 0 {
                Some("semua item Bing RSS ditolak filter relevansi (indikasi hasil decoy/tidak relevan)".into())
            } else {
                None
            };
            (
                kept,
                ProviderDiag {
                    provider: "bing_rss".into(),
                    ok: true,
                    elapsed_ms: t0.elapsed().as_millis() as u64,
                    raw_items: raw_n,
                    kept_items: kept_n,
                    note,
                },
            )
        }
        Ok(resp) => (
            Vec::new(),
            ProviderDiag {
                provider: "bing_rss".into(),
                ok: false,
                elapsed_ms: t0.elapsed().as_millis() as u64,
                raw_items: 0,
                kept_items: 0,
                note: Some(format!("HTTP {}", resp.status)),
            },
        ),
        Err(e) => (
            Vec::new(),
            ProviderDiag {
                provider: "bing_rss".into(),
                ok: false,
                elapsed_ms: t0.elapsed().as_millis() as u64,
                raw_items: 0,
                kept_items: 0,
                note: Some(e),
            },
        ),
    }
}

pub fn search_google_news_rss(
    agent: &Agent,
    query: &str,
    lang: &str,
    limit: usize,
    deadline: Instant,
) -> (Vec<SearchResult>, ProviderDiag) {
    let t0 = Instant::now();
    let (hl, gl, ceid) = if lang.eq_ignore_ascii_case("en") {
        ("en", "US", "US:en")
    } else {
        ("id", "ID", "ID:id")
    };
    let url = format!(
        "https://news.google.com/rss/search?q={}&hl={}&gl={}&ceid={}",
        url_encode(query),
        hl,
        gl,
        url_encode(ceid)
    );
    match fetch_bounded(agent, &url, 48 * 1024, DEFAULT_BROWSER_UA, "id-ID,id;q=0.9,en;q=0.8", false, deadline) {
        Ok(resp) if resp.status == 200 => {
            let xml = String::from_utf8_lossy(&resp.body);
            let mut items = parse_rss_items(&xml, "google_news_rss", limit.max(10));
            let raw_n = items.len();
            sort_results_newest_first(&mut items);
            items.truncate(limit);
            let n = items.len();
            (
                items,
                ProviderDiag {
                    provider: "google_news_rss".into(),
                    ok: true,
                    elapsed_ms: t0.elapsed().as_millis() as u64,
                    raw_items: raw_n,
                    kept_items: n,
                    note: None,
                },
            )
        }
        Ok(resp) => (
            Vec::new(),
            ProviderDiag {
                provider: "google_news_rss".into(),
                ok: false,
                elapsed_ms: t0.elapsed().as_millis() as u64,
                raw_items: 0,
                kept_items: 0,
                note: Some(format!("HTTP {}", resp.status)),
            },
        ),
        Err(e) => (
            Vec::new(),
            ProviderDiag {
                provider: "google_news_rss".into(),
                ok: false,
                elapsed_ms: t0.elapsed().as_millis() as u64,
                raw_items: 0,
                kept_items: 0,
                note: Some(e),
            },
        ),
    }
}

/// Optional explicit DDG HTML probe (never bypasses ISP DNS/TLS blocks or CAPTCHA).
pub fn search_ddg_html(
    agent: &Agent,
    query: &str,
    limit: usize,
    deadline: Instant,
) -> (Vec<SearchResult>, ProviderDiag) {
    let t0 = Instant::now();
    let url = format!(
        "https://html.duckduckgo.com/html/?q={}&kl=id-id",
        url_encode(query)
    );
    match fetch_bounded(agent, &url, 64 * 1024, DEFAULT_BROWSER_UA, "id-ID,id;q=0.9,en;q=0.8", false, deadline) {
        Ok(resp) if resp.status == 200 => {
            let body = String::from_utf8_lossy(&resp.body);
            let low = body.to_ascii_lowercase();
            if low.contains("captcha") || low.contains("anomaly.js") || low.contains("are you a robot") {
                return (
                    Vec::new(),
                    ProviderDiag {
                        provider: "ddg_html".into(),
                        ok: false,
                        elapsed_ms: t0.elapsed().as_millis() as u64,
                        raw_items: 0,
                        kept_items: 0,
                        note: Some("diblokir anti-bot/CAPTCHA (tidak dilewati)".into()),
                    },
                );
            }
            let mut items = Vec::new();
            let mut pos = 0usize;
            while items.len() < limit {
                let Some(rel) = body[pos..].find("class=\"result__a\"") else {
                    break;
                };
                let tag_start = pos + rel;
                let Some(href_rel) = body[tag_start..].find("href=\"") else {
                    break;
                };
                let href_start = tag_start + href_rel + 6;
                let Some(href_end) = body[href_start..].find('"') else {
                    break;
                };
                let raw_link = decode_html_entities(&body[href_start..href_start + href_end]);
                let Some(gt_rel) = body[href_start + href_end..].find('>') else {
                    break;
                };
                let text_start = href_start + href_end + gt_rel + 1;
                let Some(end_a) = body[text_start..].find("</a>") else {
                    break;
                };
                let title = clean_snippet(&body[text_start..text_start + end_a], 140);
                pos = text_start + end_a + 4;
                if raw_link.starts_with("https://") || raw_link.starts_with("http://") {
                    items.push(SearchResult {
                        title,
                        source: extract_host_display(&raw_link),
                        url: raw_link,
                        snippet: String::new(),
                        provider: "ddg_html".into(),
                        published: None,
                        readable_direct: true,
                    });
                }
            }
            let n = items.len();
            (
                items,
                ProviderDiag {
                    provider: "ddg_html".into(),
                    ok: true,
                    elapsed_ms: t0.elapsed().as_millis() as u64,
                    raw_items: n,
                    kept_items: n,
                    note: None,
                },
            )
        }
        Ok(resp) => (
            Vec::new(),
            ProviderDiag {
                provider: "ddg_html".into(),
                ok: false,
                elapsed_ms: t0.elapsed().as_millis() as u64,
                raw_items: 0,
                kept_items: 0,
                note: Some(format!("HTTP {}", resp.status)),
            },
        ),
        Err(e) => (
            Vec::new(),
            ProviderDiag {
                provider: "ddg_html".into(),
                ok: false,
                elapsed_ms: t0.elapsed().as_millis() as u64,
                raw_items: 0,
                kept_items: 0,
                note: Some(e),
            },
        ),
    }
}

pub fn run_search(
    agent: &Agent,
    raw_query: &str,
    provider_mode: &str,
    lang: &str,
    max_results: usize,
    deadline: Instant,
) -> SearchOutcome {
    let norm_query = normalize_indonesian_query(raw_query);
    let keywords = extract_keywords(&norm_query);
    let max_res = max_results.clamp(1, 8);

    let mut all_items = Vec::new();
    let mut diags = Vec::new();

    match provider_mode {
        "wikipedia" => {
            let (mut items, d) = search_wikipedia(agent, &norm_query, lang, max_res, deadline);
            diags.push(d);
            all_items.append(&mut items);
        }
        "bing" => {
            let (mut items, d) = search_bing_rss(agent, &norm_query, &keywords, lang, max_res, deadline);
            diags.push(d);
            all_items.append(&mut items);
        }
        "gnews" => {
            let (mut items, d) = search_google_news_rss(agent, &norm_query, lang, max_res, deadline);
            diags.push(d);
            all_items.append(&mut items);
        }
        "ddg" => {
            let (mut items, d) = search_ddg_html(agent, &norm_query, max_res, deadline);
            diags.push(d);
            all_items.append(&mut items);
        }
        _ => {
            // Standalone Indonesia-resilient auto cascade with intent-aware freshness routing:
            let pure_news = is_pure_news_query(raw_query);
            let recency = is_news_recency_query(raw_query);

            if pure_news {
                // News-first with explicit freshness window cascade (e.g. "hari ini" -> when:1d -> 3d -> 7d;
                // "7 hari"/"minggu ini" -> when:7d -> 14d; general -> when:7d), sorted newest-first.
                // Skip Wikipedia so timeless entries ("Berita", "BeritaSatu") never crowd out news.
                let topic = clean_news_topic(&norm_query);
                let windows = choose_freshness_windows(raw_query);
                if windows.is_empty() {
                    let q_plain = build_news_search_query(&topic, None);
                    let (mut gn, dg) = search_google_news_rss(agent, &q_plain, lang, max_res, deadline);
                    diags.push(dg);
                    all_items.append(&mut gn);
                } else {
                    for (idx, w) in windows.iter().enumerate() {
                        if Instant::now() >= deadline {
                            break;
                        }
                        let qw = build_news_search_query(&topic, Some(w));
                        let (mut gn, mut dg) = search_google_news_rss(agent, &qw, lang, max_res, deadline);
                        if dg.note.is_none() {
                            dg.note = Some(if idx == 0 {
                                format!("window={}", w)
                            } else {
                                format!("fallback_window={}", w)
                            });
                        }
                        diags.push(dg);
                        all_items.append(&mut gn);
                        if all_items.len() >= 2 {
                            break;
                        }
                    }
                }
                if all_items.len() < max_res && Instant::now() < deadline {
                    let (mut bing_items, db) = search_bing_rss(agent, &topic, &extract_keywords(&topic), lang, 2, deadline);
                    diags.push(db);
                    all_items.append(&mut bing_items);
                }
                if all_items.is_empty() && Instant::now() < deadline {
                    let (mut wiki_items, dw) = search_wikipedia(agent, &topic, lang, 2, deadline);
                    diags.push(dw);
                    all_items.append(&mut wiki_items);
                }
            } else if recency {
                // Live-data/recency (e.g. kurs dolar hari ini, harga emas antam hari ini):
                // Bing RSS first for direct readable pages (bca.co.id, harga-emas.co.id),
                // then fresh Google News using explicit window sorted newest-first; skip Wikipedia filler if covered.
                if Instant::now() < deadline {
                    let (mut bing_items, db) = search_bing_rss(agent, &norm_query, &keywords, lang, 3, deadline);
                    diags.push(db);
                    all_items.append(&mut bing_items);
                }
                if all_items.len() < max_res && Instant::now() < deadline {
                    let topic = clean_news_topic(&norm_query);
                    let windows = choose_freshness_windows(raw_query);
                    let first_win = windows.first().copied();
                    let qw = build_news_search_query(&topic, first_win);
                    let need = max_res.saturating_sub(all_items.len()).max(2);
                    let (mut gn_items, mut dg) = search_google_news_rss(agent, &qw, lang, need, deadline);
                    if dg.note.is_none() {
                        if let Some(w) = first_win {
                            dg.note = Some(format!("window={}", w));
                        }
                    }
                    diags.push(dg);
                    all_items.append(&mut gn_items);
                }
                if all_items.len() < 2 && Instant::now() < deadline {
                    let (mut wiki_items, dw) = search_wikipedia(agent, &norm_query, lang, 2, deadline);
                    diags.push(dw);
                    all_items.append(&mut wiki_items);
                }
            } else {
                // Factual/encyclopedic cascade (e.g. "apa itu tembiluk", "tembiluk shipworm"):
                // 1. Wikipedia (official JSON API, zero CAPTCHA)
                let (mut wiki_items, dw) = search_wikipedia(agent, &norm_query, lang, 2, deadline);
                diags.push(dw);
                if wiki_items.is_empty() && !lang.eq_ignore_ascii_case("en") && Instant::now() < deadline {
                    let (mut en_items, de) = search_wikipedia(agent, &norm_query, "en", 2, deadline);
                    diags.push(de);
                    wiki_items.append(&mut en_items);
                }
                all_items.append(&mut wiki_items);

                // 2. Bing RSS (direct canonical URLs, strictly guarded by anti-poisoning relevance gate)
                if Instant::now() < deadline {
                    let (mut bing_items, db) = search_bing_rss(agent, &norm_query, &keywords, lang, 3, deadline);
                    diags.push(db);
                    all_items.append(&mut bing_items);
                }

                // 3. Google News RSS (sorted newest-first)
                if all_items.len() < max_res && Instant::now() < deadline {
                    let need = max_res.saturating_sub(all_items.len()).max(2);
                    let (mut gn_items, dg) = search_google_news_rss(agent, &norm_query, lang, need, deadline);
                    diags.push(dg);
                    all_items.append(&mut gn_items);
                }
            }
        }
    }

    // Deduplicate by normalized URL or title prefix and scan for prompt injection flags.
    let mut seen_urls = HashSet::new();
    let mut seen_titles = HashSet::new();
    let mut deduped = Vec::new();
    let mut flags = Vec::new();

    for it in all_items {
        let ukey = if it.url.is_empty() {
            String::new()
        } else {
            it.url.trim_end_matches('/').to_ascii_lowercase()
        };
        let tkey: String = it
            .title
            .to_ascii_lowercase()
            .chars()
            .filter(|c| c.is_alphanumeric())
            .take(36)
            .collect();
        if (!ukey.is_empty() && !seen_urls.insert(ukey)) || (!tkey.is_empty() && !seen_titles.insert(tkey)) {
            continue;
        }
        for f in detect_prompt_injection_markers(&format!("{} {}", it.title, it.snippet)) {
            if !flags.contains(&f) {
                flags.push(f);
            }
        }
        deduped.push(it);
        if deduped.len() >= max_res {
            break;
        }
    }

    SearchOutcome {
        query: raw_query.to_string(),
        normalized_query: norm_query,
        results: deduped,
        providers: diags,
        injection_flags: flags,
    }
}

/// Pure-Rust YouTube signatureCipher parser and player-JS transform engine.
/// Zero external JS runtime (no Python, Node.js, Deno, QuickJS, or Boa).

#[derive(Debug, Clone, PartialEq, Eq)]
pub enum SigOp {
    Reverse,
    Splice(usize),
    Swap(usize),
}

pub fn percent_decode(input: &str) -> String {
    let bytes = input.as_bytes();
    let mut out = Vec::with_capacity(bytes.len());
    let mut i = 0;
    while i < bytes.len() {
        if bytes[i] == b'+' {
            out.push(b' ');
            i += 1;
        } else if bytes[i] == b'%' && i + 2 < bytes.len() {
            if let (Some(h), Some(l)) = (hex_val(bytes[i + 1]), hex_val(bytes[i + 2])) {
                out.push((h << 4) | l);
                i += 3;
                continue;
            }
            out.push(bytes[i]);
            i += 1;
        } else {
            out.push(bytes[i]);
            i += 1;
        }
    }
    String::from_utf8_lossy(&out).into_owned()
}

pub fn percent_encode(input: &str) -> String {
    let mut out = String::with_capacity(input.len() + 16);
    for b in input.bytes() {
        if b.is_ascii_alphanumeric() || matches!(b, b'-' | b'_' | b'.' | b'~') {
            out.push(b as char);
        } else {
            out.push('%');
            out.push(hex_char(b >> 4));
            out.push(hex_char(b & 0x0f));
        }
    }
    out
}

fn hex_val(b: u8) -> Option<u8> {
    match b {
        b'0'..=b'9' => Some(b - b'0'),
        b'a'..=b'f' => Some(b - b'a' + 10),
        b'A'..=b'F' => Some(b - b'A' + 10),
        _ => None,
    }
}

fn hex_char(n: u8) -> char {
    match n {
        0..=9 => (b'0' + n) as char,
        10..=15 => (b'A' + (n - 10)) as char,
        _ => '0',
    }
}

#[derive(Debug, Clone)]
pub struct CipherParams {
    pub s: String,
    pub sp: String,
    pub url: String,
}

pub fn parse_signature_cipher(raw: &str) -> Result<CipherParams, String> {
    let mut s = None;
    let mut sp = String::from("signature");
    let mut url = None;
    for pair in raw.split('&') {
        if let Some((k, v)) = pair.split_once('=') {
            match k {
                "s" => s = Some(percent_decode(v)),
                "sp" => sp = percent_decode(v),
                "url" => url = Some(percent_decode(v)),
                _ => {}
            }
        }
    }
    let s = s.ok_or_else(|| "signatureCipher missing s parameter".to_string())?;
    let url = url.ok_or_else(|| "signatureCipher missing url parameter".to_string())?;
    Ok(CipherParams { s, sp, url })
}

pub fn apply_ops(sig: &str, ops: &[SigOp]) -> String {
    let mut chars: Vec<char> = sig.chars().collect();
    for op in ops {
        match *op {
            SigOp::Reverse => chars.reverse(),
            SigOp::Splice(n) => {
                if n < chars.len() {
                    chars.drain(0..n);
                } else {
                    chars.clear();
                }
            }
            SigOp::Swap(n) => {
                if !chars.is_empty() {
                    let idx = n % chars.len();
                    chars.swap(0, idx);
                }
            }
        }
    }
    chars.into_iter().collect()
}

/// Extract ordered signature transform operations from a YouTube player JS bundle.
/// Matches standard `function(a){a=a.split("");OBJ.fn(a,N);...return a.join("")}` patterns.
pub fn parse_ops_from_player_js(js: &str) -> Result<Vec<SigOp>, String> {
    let marker = r#"=a.split("");"#;
    let mut search_from = 0;
    while let Some(rel) = js[search_from..].find(marker) {
        let start = search_from + rel + marker.len();
        let end_rel = match js[start..].find(r#"return a.join("")"#) {
            Some(e) if e < 1200 => e,
            _ => {
                search_from = start;
                continue;
            }
        };
        let body = &js[start..start + end_rel];
        let mut calls: Vec<(&str, &str, usize)> = Vec::new();
        for stmt in body.split(';') {
            let stmt = stmt.trim();
            if stmt.is_empty() {
                continue;
            }
            if let Some(call) = parse_helper_call(stmt) {
                calls.push(call);
            }
        }
        if calls.is_empty() {
            search_from = start;
            continue;
        }
        let obj_name = calls[0].0;
        let obj_body = find_helper_object(js, obj_name)
            .ok_or_else(|| format!("helper object '{}' not found in player JS", obj_name))?;
        let mut ops = Vec::with_capacity(calls.len());
        for (_, method, arg) in calls {
            let op = classify_helper_method(obj_body, method, arg)?;
            ops.push(op);
        }
        return Ok(ops);
    }
    Err("signature decipher function not found in player JS".to_string())
}

fn parse_helper_call(stmt: &str) -> Option<(&str, &str, usize)> {
    // Handles: OBJ.fn(a,3) or OBJ["fn"](a,3) or OBJ['fn'](a,3)
    let paren = stmt.find("(a,")?;
    let callee = &stmt[..paren];
    let rest = &stmt[paren + 3..];
    let close = rest.find(')')?;
    let arg_str = rest[..close].trim();
    let arg: usize = arg_str.parse().ok()?;

    if let Some((obj, method)) = callee.split_once('.') {
        return Some((obj.trim(), method.trim(), arg));
    }
    if let Some(lb) = callee.find('[') {
        let obj = callee[..lb].trim();
        let inner = callee[lb + 1..].trim_end_matches(']').trim();
        let method = inner.trim_matches('"').trim_matches('\'');
        if !obj.is_empty() && !method.is_empty() {
            return Some((obj, method, arg));
        }
    }
    None
}

fn find_helper_object<'a>(js: &'a str, obj_name: &str) -> Option<&'a str> {
    let patterns = [
        format!("var {}={{", obj_name),
        format!("let {}={{", obj_name),
        format!("const {}={{", obj_name),
        format!(";{}={{", obj_name),
    ];
    for pat in &patterns {
        if let Some(pos) = js.find(pat.as_str()) {
            let start = pos + pat.len();
            let mut depth = 1usize;
            let bytes = js.as_bytes();
            let mut i = start;
            while i < bytes.len() && i - start < 4096 {
                match bytes[i] {
                    b'{' => depth += 1,
                    b'}' => {
                        depth -= 1;
                        if depth == 0 {
                            return Some(&js[start..i]);
                        }
                    }
                    _ => {}
                }
                i += 1;
            }
        }
    }
    None
}

fn classify_helper_method(obj_body: &str, method: &str, arg: usize) -> Result<SigOp, String> {
    let candidates = [
        format!("{}:function(", method),
        format!("\"{}\":function(", method),
        format!("'{}':function(", method),
    ];
    for pat in &candidates {
        if let Some(pos) = obj_body.find(pat.as_str()) {
            let slice = &obj_body[pos..];
            let open = slice.find('{').ok_or_else(|| format!("malformed method {}", method))?;
            let close = slice[open..].find('}').ok_or_else(|| format!("unclosed method {}", method))?;
            let fn_body = &slice[open + 1..open + close];
            if fn_body.contains(".reverse()") {
                return Ok(SigOp::Reverse);
            }
            if fn_body.contains(".splice(") {
                return Ok(SigOp::Splice(arg));
            }
            if fn_body.contains('%') || fn_body.contains("a[0]") {
                return Ok(SigOp::Swap(arg));
            }
            return Err(format!("unrecognized helper body for {}: {}", method, fn_body));
        }
    }
    Err(format!("helper method '{}' not found", method))
}

pub fn decipher_signature_cipher(raw_cipher: &str, player_js: &str) -> Result<String, String> {
    let params = parse_signature_cipher(raw_cipher)?;
    let ops = parse_ops_from_player_js(player_js)?;
    let sig = apply_ops(&params.s, &ops);
    let sep = if params.url.contains('?') { '&' } else { '?' };
    Ok(format!("{}{}{}={}", params.url, sep, params.sp, percent_encode(&sig)))
}

#[cfg(test)]
mod tests {
    use super::*;

    const SAMPLE_PLAYER_JS: &str = r#"
var $xY={rV:function(a){a.reverse()},sP:function(a,b){a.splice(0,b)},"sW":function(a,b){var c=a[0];a[0]=a[b%a.length];a[b%a.length]=c}};
var dec=function(a){a=a.split("");$xY.sW(a,2);$xY.rV(a,42);$xY.sP(a,1);$xY["sW"](a,3);return a.join("")};
"#;

    #[test]
    fn test_parse_and_apply_player_js_ops() {
        let ops = parse_ops_from_player_js(SAMPLE_PLAYER_JS).expect("parse ops");
        assert_eq!(ops, vec![SigOp::Swap(2), SigOp::Reverse, SigOp::Splice(1), SigOp::Swap(3)]);
        // Start: "ABCDEF"
        // Swap(2): "CBADEF"
        // Reverse: "FEDABC"
        // Splice(1): "EDABC"
        // Swap(3): "BDAEC"
        assert_eq!(apply_ops("ABCDEF", &ops), "BDAEC");
    }

    #[test]
    fn test_decipher_signature_cipher_full() {
        let raw = "s=ABCDEF&sp=sig&url=https%3A%2F%2Frr1.googlevideo.com%2Fvideoplayback%3Fitag%3D140";
        let out = decipher_signature_cipher(raw, SAMPLE_PLAYER_JS).expect("decipher");
        assert_eq!(out, "https://rr1.googlevideo.com/videoplayback?itag=140&sig=BDAEC");
    }
}

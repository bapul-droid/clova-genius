mod decipher;
mod innertube;

use std::env;
use std::process;
use std::time::Instant;

fn usage() -> ! {
    eprintln!(
        "clova-yt-rust v0.1.0 (pure-Rust one-shot YouTube extractor)\n\
         Usage:\n\
         \tclova-yt-rust search <query> [--limit N]\n\
         \tclova-yt-rust extract <video_id_or_url> [--client auto|visionos|ios|android] [--verify-bytes N] [--url-only]\n\
         \tclova-yt-rust resolve <query_or_url> [--client auto|visionos|ios|android] [--verify-bytes N] [--url-only]\n\
         \tclova-yt-rust test-decipher"
    );
    process::exit(2);
}

fn main() {
    let args: Vec<String> = env::args().skip(1).collect();
    if args.is_empty() {
        usage();
    }
    let cmd = args[0].as_str();
    match cmd {
        "test-decipher" => {
            let sample_js = r#"var $xY={rV:function(a){a.reverse()},sP:function(a,b){a.splice(0,b)},"sW":function(a,b){var c=a[0];a[0]=a[b%a.length];a[b%a.length]=c}};var dec=function(a){a=a.split("");$xY.sW(a,2);$xY.rV(a,42);$xY.sP(a,1);$xY["sW"](a,3);return a.join("")};"#;
            let raw = "s=ABCDEF&sp=sig&url=https%3A%2F%2Frr1.googlevideo.com%2Fvideoplayback%3Fitag%3D140";
            match decipher::decipher_signature_cipher(raw, sample_js) {
                Ok(out) if out == "https://rr1.googlevideo.com/videoplayback?itag=140&sig=BDAEC" => {
                    println!(r#"{{"ok":true,"decipher_self_test":"PASS","url":"{}"}}"#, out);
                }
                Ok(other) => {
                    eprintln!("decipher mismatch: {}", other);
                    process::exit(1);
                }
                Err(e) => {
                    eprintln!("decipher error: {}", e);
                    process::exit(1);
                }
            }
        }
        "search" => {
            let mut query_parts = Vec::new();
            let mut limit = 5usize;
            let mut i = 1;
            while i < args.len() {
                if args[i] == "--limit" && i + 1 < args.len() {
                    limit = args[i + 1].parse().unwrap_or(5);
                    i += 2;
                } else {
                    query_parts.push(args[i].as_str());
                    i += 1;
                }
            }
            if query_parts.is_empty() {
                usage();
            }
            let query = query_parts.join(" ");
            let agent = innertube::build_agent();
            let t0 = Instant::now();
            match innertube::search(&agent, &query, limit) {
                Ok(items) => {
                    let out = serde_json::json!({
                        "ok": true,
                        "query": query,
                        "search_ms": t0.elapsed().as_millis() as u64,
                        "results": items,
                    });
                    println!("{}", out);
                }
                Err(e) => {
                    eprintln!("{}", serde_json::json!({"ok": false, "error": e}));
                    process::exit(1);
                }
            }
        }
        "extract" | "resolve" => {
            let mut input_parts = Vec::new();
            let mut client = String::from("auto");
            let mut verify_bytes: usize = 0;
            let mut url_only = false;
            let mut i = 1;
            while i < args.len() {
                match args[i].as_str() {
                    "--client" if i + 1 < args.len() => {
                        client = args[i + 1].to_lowercase();
                        i += 2;
                    }
                    "--verify-bytes" if i + 1 < args.len() => {
                        verify_bytes = args[i + 1].parse().unwrap_or(0);
                        i += 2;
                    }
                    "--url-only" => {
                        url_only = true;
                        i += 1;
                    }
                    other => {
                        input_parts.push(other);
                        i += 1;
                    }
                }
            }
            if input_parts.is_empty() {
                usage();
            }
            let input = input_parts.join(" ");
            let agent = innertube::build_agent();

            let (vid, search_ms) = if let Some(id) = innertube::extract_video_id(&input) {
                (id, 0u64)
            } else if cmd == "resolve" {
                let ts = Instant::now();
                match innertube::search(&agent, &input, 3) {
                    Ok(items) => (items[0].video_id.clone(), ts.elapsed().as_millis() as u64),
                    Err(e) => {
                        eprintln!("{}", serde_json::json!({"ok": false, "error": e}));
                        process::exit(1);
                    }
                }
            } else {
                eprintln!(
                    "{}",
                    serde_json::json!({"ok": false, "error": format!("invalid video id/url: {}", input)})
                );
                process::exit(1);
            };

            match innertube::extract_audio(&agent, &vid, &client, search_ms) {
                Ok(mut res) => {
                    if verify_bytes > 0 {
                        match innertube::verify_stream(&agent, &res.url, verify_bytes) {
                            Ok(chk) => res.stream_check = Some(chk),
                            Err(e) => {
                                eprintln!("{}", serde_json::json!({"ok": false, "error": e, "video_id": vid}));
                                process::exit(1);
                            }
                        }
                    }
                    if url_only {
                        println!("{}", res.url);
                    } else {
                        println!("{}", serde_json::to_string(&res).unwrap());
                    }
                }
                Err(e) => {
                    eprintln!("{}", serde_json::json!({"ok": false, "error": e}));
                    process::exit(1);
                }
            }
        }
        _ => usage(),
    }
}

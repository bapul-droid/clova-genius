use std::time::Instant;

use serde::Serialize;
use serde_json::Value;
use ureq::Agent;

use crate::http_client::{fetch_bounded, WIKIMEDIA_UA};
use crate::providers::url_encode;

#[derive(Debug, Clone, Serialize)]
pub struct GeoPlace {
    pub name: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub admin1: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub country: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub country_code: String,
    pub latitude: f64,
    pub longitude: f64,
    pub timezone: String,
}

#[derive(Debug, Clone, Serialize)]
pub struct CurrentWeather {
    pub time: String,
    pub temperature_c: f64,
    pub feels_like_c: f64,
    pub humidity_pct: i64,
    pub wind_kmh: f64,
    pub precipitation_mm: f64,
    pub weather_code: i64,
    pub condition: String,
    pub is_day: bool,
}

#[derive(Debug, Clone, Serialize)]
pub struct HourlyPoint {
    pub time: String,
    pub temperature_c: f64,
    pub rain_prob_pct: i64,
    pub weather_code: i64,
    pub condition: String,
}

#[derive(Debug, Clone, Serialize)]
pub struct DailyPoint {
    pub date: String,
    pub temp_min_c: f64,
    pub temp_max_c: f64,
    pub rain_prob_pct: i64,
    pub weather_code: i64,
    pub condition: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub sunrise: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub sunset: String,
}

#[derive(Debug, Clone, Serialize)]
pub struct WeatherReport {
    pub ok: bool,
    pub provider: String,
    pub location: GeoPlace,
    pub current: CurrentWeather,
    pub hourly: Vec<HourlyPoint>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tomorrow: Option<DailyPoint>,
    pub daily: Vec<DailyPoint>,
    pub summary_id: String,
    pub elapsed_ms: u64,
}

/// Maps WMO weather interpretation codes (Open-Meteo) to concise Indonesian descriptions.
pub fn wmo_condition_id(code: i64) -> &'static str {
    match code {
        0 => "Cerah",
        1 => "Cerah berawan",
        2 => "Berawan sebagian",
        3 => "Mendung",
        45 | 48 => "Berkabut",
        51 => "Gerimis ringan",
        53 => "Gerimis sedang",
        55 => "Gerimis lebat",
        56 | 57 => "Gerimis dingin",
        61 => "Hujan ringan",
        63 => "Hujan sedang",
        65 => "Hujan lebat",
        66 | 67 => "Hujan dingin",
        71 | 73 | 75 | 77 => "Salju",
        80 => "Hujan lokal ringan",
        81 => "Hujan lokal sedang",
        82 => "Hujan lokal lebat",
        85 | 86 => "Hujan salju",
        95 => "Hujan disertai petir",
        96 | 99 => "Badai petir dan hujan es",
        _ => "Kondisi bervariasi",
    }
}

pub fn parse_geocode_json(raw: &[u8]) -> Result<Vec<GeoPlace>, String> {
    let val: Value =
        serde_json::from_slice(raw).map_err(|e| format!("JSON geocoding tidak valid: {}", e))?;
    let arr = match val["results"].as_array() {
        Some(a) => a,
        None => return Ok(Vec::new()),
    };
    let mut out = Vec::with_capacity(arr.len());
    for item in arr {
        let name = item["name"].as_str().unwrap_or("").trim().to_string();
        let lat = match item["latitude"].as_f64() {
            Some(v) => v,
            None => continue,
        };
        let lon = match item["longitude"].as_f64() {
            Some(v) => v,
            None => continue,
        };
        if name.is_empty() {
            continue;
        }
        out.push(GeoPlace {
            name,
            admin1: item["admin1"].as_str().unwrap_or("").trim().to_string(),
            country: item["country"].as_str().unwrap_or("").trim().to_string(),
            country_code: item["country_code"].as_str().unwrap_or("").trim().to_string(),
            latitude: lat,
            longitude: lon,
            timezone: item["timezone"]
                .as_str()
                .unwrap_or("Asia/Jakarta")
                .trim()
                .to_string(),
        });
    }
    // Prefer Indonesian locations first when searching Indonesian city names without country suffix.
    out.sort_by_key(|p| if p.country_code.eq_ignore_ascii_case("ID") { 0 } else { 1 });
    Ok(out)
}

pub fn geocode_location(
    agent: &Agent,
    query: &str,
    count: usize,
    deadline: Instant,
) -> Result<Vec<GeoPlace>, String> {
    let q = query.trim();
    if q.is_empty() {
        return Err("nama lokasi kosong".into());
    }
    let lim = count.clamp(1, 10);
    let url = format!(
        "https://geocoding-api.open-meteo.com/v1/search?name={}&count={}&language=id&format=json",
        url_encode(q),
        lim
    );
    let resp = fetch_bounded(agent, &url, 65_536, WIKIMEDIA_UA, "id-ID,id;q=0.9,en;q=0.8", false, deadline)?;
    if resp.status >= 400 {
        return Err(format!("geocoding HTTP {}", resp.status));
    }
    parse_geocode_json(&resp.body)
}

fn f64_at(arr: Option<&Vec<Value>>, idx: usize) -> f64 {
    arr.and_then(|a| a.get(idx))
        .and_then(|v| v.as_f64())
        .unwrap_or(0.0)
}

fn i64_at(arr: Option<&Vec<Value>>, idx: usize) -> i64 {
    arr.and_then(|a| a.get(idx))
        .and_then(|v| v.as_i64().or_else(|| v.as_f64().map(|f| f.round() as i64)))
        .unwrap_or(0)
}

fn str_at(arr: Option<&Vec<Value>>, idx: usize) -> String {
    arr.and_then(|a| a.get(idx))
        .and_then(|v| v.as_str())
        .unwrap_or("")
        .to_string()
}

pub fn parse_forecast_json(
    raw: &[u8],
    mut place: GeoPlace,
    elapsed_ms: u64,
) -> Result<WeatherReport, String> {
    let val: Value =
        serde_json::from_slice(raw).map_err(|e| format!("JSON cuaca tidak valid: {}", e))?;
    if val["error"].as_bool().unwrap_or(false) {
        let reason = val["reason"].as_str().unwrap_or("error upstream Open-Meteo");
        return Err(reason.to_string());
    }
    if let Some(tz) = val["timezone"].as_str() {
        if !tz.trim().is_empty() {
            place.timezone = tz.trim().to_string();
        }
    }

    let cur = &val["current"];
    let cur_code = cur["weather_code"].as_i64().unwrap_or(0);
    let current = CurrentWeather {
        time: cur["time"].as_str().unwrap_or("").to_string(),
        temperature_c: cur["temperature_2m"].as_f64().unwrap_or(0.0),
        feels_like_c: cur["apparent_temperature"]
            .as_f64()
            .unwrap_or_else(|| cur["temperature_2m"].as_f64().unwrap_or(0.0)),
        humidity_pct: cur["relative_humidity_2m"].as_i64().unwrap_or(0),
        wind_kmh: cur["wind_speed_10m"].as_f64().unwrap_or(0.0),
        precipitation_mm: cur["precipitation"].as_f64().unwrap_or(0.0),
        weather_code: cur_code,
        condition: wmo_condition_id(cur_code).to_string(),
        is_day: cur["is_day"].as_i64().unwrap_or(1) != 0,
    };

    // Extract up to 24 upcoming hourly points starting from current.time (hour prefix).
    let h_times = val["hourly"]["time"].as_array();
    let h_temps = val["hourly"]["temperature_2m"].as_array();
    let h_probs = val["hourly"]["precipitation_probability"].as_array();
    let h_codes = val["hourly"]["weather_code"].as_array();
    let cur_hour_prefix = if current.time.len() >= 13 {
        &current.time[..13]
    } else {
        ""
    };
    let mut start_idx = 0usize;
    if let Some(times) = h_times {
        if !cur_hour_prefix.is_empty() {
            if let Some(pos) = times.iter().position(|v| {
                v.as_str()
                    .map(|s| s.starts_with(cur_hour_prefix) || s >= current.time.as_str())
                    .unwrap_or(false)
            }) {
                start_idx = pos;
            }
        }
    }
    let mut hourly = Vec::new();
    if let Some(times) = h_times {
        for idx in start_idx..(start_idx + 24).min(times.len()) {
            let code = i64_at(h_codes, idx);
            hourly.push(HourlyPoint {
                time: str_at(h_times, idx),
                temperature_c: f64_at(h_temps, idx),
                rain_prob_pct: i64_at(h_probs, idx),
                weather_code: code,
                condition: wmo_condition_id(code).to_string(),
            });
        }
    }

    let d_times = val["daily"]["time"].as_array();
    let d_min = val["daily"]["temperature_2m_min"].as_array();
    let d_max = val["daily"]["temperature_2m_max"].as_array();
    let d_prob = val["daily"]["precipitation_probability_max"].as_array();
    let d_codes = val["daily"]["weather_code"].as_array();
    let d_rise = val["daily"]["sunrise"].as_array();
    let d_set = val["daily"]["sunset"].as_array();
    let mut daily = Vec::new();
    if let Some(times) = d_times {
        for idx in 0..times.len() {
            let code = i64_at(d_codes, idx);
            daily.push(DailyPoint {
                date: str_at(d_times, idx),
                temp_min_c: f64_at(d_min, idx),
                temp_max_c: f64_at(d_max, idx),
                rain_prob_pct: i64_at(d_prob, idx),
                weather_code: code,
                condition: wmo_condition_id(code).to_string(),
                sunrise: str_at(d_rise, idx),
                sunset: str_at(d_set, idx),
            });
        }
    }

    let tomorrow = daily.get(1).cloned();
    let loc_label = if !place.admin1.is_empty() && !place.name.eq_ignore_ascii_case(&place.admin1) {
        format!("{}, {}", place.name, place.admin1)
    } else {
        place.name.clone()
    };
    let mut summary_id = format!(
        "Cuaca di {} saat ini {}, suhu {:.1}°C (terasa {:.1}°C), kelembapan {}%, angin {:.1} km/jam.",
        loc_label,
        current.condition.to_ascii_lowercase(),
        current.temperature_c,
        current.feels_like_c,
        current.humidity_pct,
        current.wind_kmh
    );
    if let Some(ref tmr) = tomorrow {
        summary_id.push_str(&format!(
            " Besok diperkirakan {}, suhu {:.0}–{:.0}°C, peluang hujan {}%.",
            tmr.condition.to_ascii_lowercase(),
            tmr.temp_min_c,
            tmr.temp_max_c,
            tmr.rain_prob_pct
        ));
    }

    Ok(WeatherReport {
        ok: true,
        provider: "open-meteo".to_string(),
        location: place,
        current,
        hourly,
        tomorrow,
        daily,
        summary_id,
        elapsed_ms,
    })
}

pub fn fetch_weather(
    agent: &Agent,
    location_query: Option<&str>,
    lat: Option<f64>,
    lon: Option<f64>,
    tz: Option<&str>,
    days: usize,
    deadline: Instant,
) -> Result<WeatherReport, String> {
    let t0 = Instant::now();
    let place = match (lat, lon) {
        (Some(la), Some(lo)) => GeoPlace {
            name: location_query
                .map(|s| s.trim().to_string())
                .filter(|s| !s.is_empty())
                .unwrap_or_else(|| format!("{:.4},{:.4}", la, lo)),
            admin1: String::new(),
            country: String::new(),
            country_code: String::new(),
            latitude: la,
            longitude: lo,
            timezone: tz
                .map(|s| s.trim().to_string())
                .filter(|s| !s.is_empty())
                .unwrap_or_else(|| "auto".to_string()),
        },
        _ => {
            let q = location_query.unwrap_or("Jakarta").trim();
            let places = geocode_location(agent, q, 5, deadline)?;
            places
                .into_iter()
                .next()
                .ok_or_else(|| format!("lokasi '{}' tidak ditemukan", q))?
        }
    };

    let d = days.clamp(1, 7);
    let tz_param = if place.timezone.is_empty() {
        "auto"
    } else {
        place.timezone.as_str()
    };
    let url = format!(
        "https://api.open-meteo.com/v1/forecast?latitude={:.5}&longitude={:.5}&current=temperature_2m,relative_humidity_2m,apparent_temperature,precipitation,weather_code,wind_speed_10m,is_day&hourly=temperature_2m,precipitation_probability,weather_code&daily=weather_code,temperature_2m_max,temperature_2m_min,precipitation_probability_max,sunrise,sunset&timezone={}&forecast_days={}",
        place.latitude,
        place.longitude,
        url_encode(tz_param),
        d
    );
    let resp = fetch_bounded(agent, &url, 131_072, WIKIMEDIA_UA, "id-ID,id;q=0.9,en;q=0.8", false, deadline)?;
    if resp.status >= 400 {
        return Err(format!("Open-Meteo HTTP {}", resp.status));
    }
    parse_forecast_json(&resp.body, place, t0.elapsed().as_millis() as u64)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn geocode_prefers_indonesia_and_parses_fields() {
        let sample = br#"{
            "results": [
                {"name": "Jakarta", "admin1": "Other", "country": "Otherland", "country_code": "XX", "latitude": 1.0, "longitude": 2.0, "timezone": "UTC"},
                {"name": "Jakarta", "admin1": "DKI Jakarta", "country": "Indonesia", "country_code": "ID", "latitude": -6.2088, "longitude": 106.8456, "timezone": "Asia/Jakarta"}
            ]
        }"#;
        let places = parse_geocode_json(sample).unwrap();
        assert_eq!(places.len(), 2);
        assert_eq!(places[0].country_code, "ID");
        assert_eq!(places[0].admin1, "DKI Jakarta");
        assert!((places[0].latitude - (-6.2088)).abs() < 0.001);
    }

    #[test]
    fn forecast_parses_current_hourly_tomorrow_and_daily() {
        let sample = br#"{
            "timezone": "Asia/Jakarta",
            "current": {
                "time": "2026-12-23T15:00",
                "temperature_2m": 30.5,
                "relative_humidity_2m": 72,
                "apparent_temperature": 34.2,
                "precipitation": 0.0,
                "weather_code": 2,
                "wind_speed_10m": 11.4,
                "is_day": 1
            },
            "hourly": {
                "time": ["2026-12-23T14:00", "2026-12-23T15:00", "2026-12-23T16:00"],
                "temperature_2m": [31.0, 30.5, 29.0],
                "precipitation_probability": [20, 40, 75],
                "weather_code": [2, 2, 61]
            },
            "daily": {
                "time": ["2026-12-23", "2026-12-24", "2026-12-25"],
                "weather_code": [61, 95, 3],
                "temperature_2m_min": [24.0, 23.5, 24.1],
                "temperature_2m_max": [32.0, 31.2, 32.5],
                "precipitation_probability_max": [75, 90, 40],
                "sunrise": ["2026-12-23T05:38", "2026-12-24T05:38", "2026-12-25T05:39"],
                "sunset": ["2026-12-23T18:06", "2026-12-24T18:07", "2026-12-25T18:07"]
            }
        }"#;
        let place = GeoPlace {
            name: "Jakarta".into(),
            admin1: "DKI Jakarta".into(),
            country: "Indonesia".into(),
            country_code: "ID".into(),
            latitude: -6.2088,
            longitude: 106.8456,
            timezone: "Asia/Jakarta".into(),
        };
        let rep = parse_forecast_json(sample, place, 120).unwrap();
        assert!(rep.ok);
        assert_eq!(rep.current.condition, "Berawan sebagian");
        assert_eq!(rep.hourly.len(), 2);
        assert_eq!(rep.hourly[0].time, "2026-12-23T15:00");
        assert_eq!(rep.hourly[1].condition, "Hujan ringan");
        assert_eq!(rep.daily.len(), 3);
        let tmr = rep.tomorrow.unwrap();
        assert_eq!(tmr.date, "2026-12-24");
        assert_eq!(tmr.condition, "Hujan disertai petir");
        assert!(rep.summary_id.contains("Jakarta, DKI Jakarta"));
    }
}

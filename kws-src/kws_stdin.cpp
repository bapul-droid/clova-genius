#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <ctime>
#include <deque>
#include <dlfcn.h>
#include <unistd.h>
#include <vector>

extern "C" {
#include "tensorflow/lite/experimental/microfrontend/lib/frontend.h"
#include "tensorflow/lite/experimental/microfrontend/lib/frontend_util.h"
}

static constexpr uint8_t FEATURES_STEP_SIZE = 10;
static constexpr uint8_t PREPROCESSOR_FEATURE_SIZE = 40;
static constexpr uint8_t FEATURE_DURATION_MS = 30;
static constexpr uint16_t AUDIO_SAMPLE_FREQUENCY = 16000;
static constexpr size_t SAMPLES_PER_CHUNK =
    FEATURES_STEP_SIZE * (AUDIO_SAMPLE_FREQUENCY / 1000); // 160 samples = 10 ms
static constexpr float FLOAT32_SCALE = 0.0390625f;

// TFLite C API minimal declarations (ABI-compatible with libtensorflowlite_c.so)
struct TfLiteQuantizationParams {
    float scale;
    int32_t zero_point;
};

using FnModelCreateFromFile = void *(*)(const char *);
using FnModelDelete = void (*)(void *);
using FnOptionsCreate = void *(*)();
using FnOptionsDelete = void (*)(void *);
using FnOptionsSetNumThreads = void (*)(void *, int32_t);
using FnInterpreterCreate = void *(*)(const void *, const void *);
using FnInterpreterDelete = void (*)(void *);
using FnInterpreterAllocateTensors = int (*)(void *);
using FnInterpreterInvoke = int (*)(void *);
using FnInterpreterGetInputTensor = void *(*)(const void *, int32_t);
using FnInterpreterGetOutputTensor = const void *(*)(const void *, int32_t);
using FnTensorType = int32_t (*)(const void *);
using FnTensorDim = int32_t (*)(const void *, int32_t);
using FnTensorByteSize = size_t (*)(const void *);
using FnTensorQuantizationParams = TfLiteQuantizationParams (*)(const void *);
using FnTensorCopyFromBuffer = int (*)(void *, const void *, size_t);
using FnTensorCopyToBuffer = int (*)(const void *, void *, size_t);

struct TfLiteApi {
    void *handle = nullptr;
    FnModelCreateFromFile ModelCreateFromFile = nullptr;
    FnModelDelete ModelDelete = nullptr;
    FnOptionsCreate OptionsCreate = nullptr;
    FnOptionsDelete OptionsDelete = nullptr;
    FnOptionsSetNumThreads OptionsSetNumThreads = nullptr;
    FnInterpreterCreate InterpreterCreate = nullptr;
    FnInterpreterDelete InterpreterDelete = nullptr;
    FnInterpreterAllocateTensors InterpreterAllocateTensors = nullptr;
    FnInterpreterInvoke InterpreterInvoke = nullptr;
    FnInterpreterGetInputTensor InterpreterGetInputTensor = nullptr;
    FnInterpreterGetOutputTensor InterpreterGetOutputTensor = nullptr;
    FnTensorType TensorType = nullptr;
    FnTensorDim TensorDim = nullptr;
    FnTensorByteSize TensorByteSize = nullptr;
    FnTensorQuantizationParams TensorQuantizationParams = nullptr;
    FnTensorCopyFromBuffer TensorCopyFromBuffer = nullptr;
    FnTensorCopyToBuffer TensorCopyToBuffer = nullptr;

    bool load(const char *so_path) {
        handle = dlopen(so_path, RTLD_NOW | RTLD_GLOBAL);
        if (!handle) {
            std::fprintf(stderr, "[MWW] dlopen(%s) failed: %s\n", so_path, dlerror());
            return false;
        }
#define LOAD_SYM(field, sym)                                                    \
    do {                                                                        \
        field = reinterpret_cast<decltype(field)>(dlsym(handle, sym));          \
        if (!field) {                                                           \
            std::fprintf(stderr, "[MWW] missing symbol %s\n", sym);             \
            return false;                                                       \
        }                                                                       \
    } while (0)
        LOAD_SYM(ModelCreateFromFile, "TfLiteModelCreateFromFile");
        LOAD_SYM(ModelDelete, "TfLiteModelDelete");
        LOAD_SYM(OptionsCreate, "TfLiteInterpreterOptionsCreate");
        LOAD_SYM(OptionsDelete, "TfLiteInterpreterOptionsDelete");
        LOAD_SYM(OptionsSetNumThreads, "TfLiteInterpreterOptionsSetNumThreads");
        LOAD_SYM(InterpreterCreate, "TfLiteInterpreterCreate");
        LOAD_SYM(InterpreterDelete, "TfLiteInterpreterDelete");
        LOAD_SYM(InterpreterAllocateTensors, "TfLiteInterpreterAllocateTensors");
        LOAD_SYM(InterpreterInvoke, "TfLiteInterpreterInvoke");
        LOAD_SYM(InterpreterGetInputTensor, "TfLiteInterpreterGetInputTensor");
        LOAD_SYM(InterpreterGetOutputTensor, "TfLiteInterpreterGetOutputTensor");
        LOAD_SYM(TensorType, "TfLiteTensorType");
        LOAD_SYM(TensorDim, "TfLiteTensorDim");
        LOAD_SYM(TensorByteSize, "TfLiteTensorByteSize");
        LOAD_SYM(TensorQuantizationParams, "TfLiteTensorQuantizationParams");
        LOAD_SYM(TensorCopyFromBuffer, "TfLiteTensorCopyFromBuffer");
        LOAD_SYM(TensorCopyToBuffer, "TfLiteTensorCopyToBuffer");
#undef LOAD_SYM
        return true;
    }
};

static int64_t monotonic_ms() {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return static_cast<int64_t>(ts.tv_sec) * 1000LL + ts.tv_nsec / 1000000LL;
}

static void init_frontend_cfg(FrontendConfig *cfg) {
    std::memset(cfg, 0, sizeof(*cfg));
    cfg->window.size_ms = FEATURE_DURATION_MS;
    cfg->window.step_size_ms = FEATURES_STEP_SIZE;

    cfg->filterbank.num_channels = PREPROCESSOR_FEATURE_SIZE;
    cfg->filterbank.lower_band_limit = 125.0f;
    cfg->filterbank.upper_band_limit = 7500.0f;

    cfg->noise_reduction.smoothing_bits = 10;
    cfg->noise_reduction.even_smoothing = 0.025f;
    cfg->noise_reduction.odd_smoothing = 0.06f;
    cfg->noise_reduction.min_signal_remaining = 0.05f;

    cfg->pcan_gain_control.enable_pcan = 1;
    cfg->pcan_gain_control.strength = 0.95f;
    cfg->pcan_gain_control.offset = 80.0f;
    cfg->pcan_gain_control.gain_bits = 21;

    cfg->log_scale.enable_log = 1;
    cfg->log_scale.scale_shift = 6;
}

static float env_float(const char *name, float defval) {
    const char *v = std::getenv(name);
    if (!v || !*v) return defval;
    float sign = 1.0f;
    if (*v == '-') { sign = -1.0f; ++v; }
    else if (*v == '+') { ++v; }
    float val = 0.0f;
    while (*v >= '0' && *v <= '9') {
        val = val * 10.0f + static_cast<float>(*v - '0');
        ++v;
    }
    if (*v == '.') {
        ++v;
        float frac = 0.1f;
        while (*v >= '0' && *v <= '9') {
            val += static_cast<float>(*v - '0') * frac;
            frac *= 0.1f;
            ++v;
        }
    }
    return sign * val;
}

static int env_int(const char *name, int defval) {
    const char *v = std::getenv(name);
    if (!v || !*v) return defval;
    int sign = 1;
    if (*v == '-') { sign = -1; ++v; }
    else if (*v == '+') { ++v; }
    int val = 0;
    while (*v >= '0' && *v <= '9') {
        val = val * 10 + (*v - '0');
        ++v;
    }
    return sign * val;
}

struct WakeEngine {
    TfLiteApi api;
    void *model = nullptr;
    void *opts = nullptr;
    void *interp = nullptr;
    void *in_tensor = nullptr;
    const void *out_tensor = nullptr;

    int32_t stride = 3;
    int32_t in_type = 9;
    int32_t out_type = 3;
    TfLiteQuantizationParams in_q{1.0f, 0};
    TfLiteQuantizationParams out_q{1.0f, 0};

    FrontendConfig fe_cfg;
    FrontendState fe_st;
    bool fe_ready = false;

    std::vector<float> feat_accum;
    std::deque<float> probs;
    size_t window_size = 5;

    bool init(const char *so_path, const char *model_path, int threads, size_t win_sz) {
        window_size = win_sz;
        if (!api.load(so_path)) return false;
        model = api.ModelCreateFromFile(model_path);
        if (!model) {
            std::fprintf(stderr, "[MWW] failed to load model: %s\n", model_path);
            return false;
        }
        opts = api.OptionsCreate();
        api.OptionsSetNumThreads(opts, threads);
        init_frontend_cfg(&fe_cfg);
        return reset_state();
    }

    bool reset_state() {
        if (interp) {
            api.InterpreterDelete(interp);
            interp = nullptr;
        }
        interp = api.InterpreterCreate(model, opts);
        if (!interp) {
            std::fprintf(stderr, "[MWW] InterpreterCreate failed\n");
            return false;
        }
        if (api.InterpreterAllocateTensors(interp) != 0) {
            std::fprintf(stderr, "[MWW] AllocateTensors failed\n");
            return false;
        }
        in_tensor = api.InterpreterGetInputTensor(interp, 0);
        out_tensor = api.InterpreterGetOutputTensor(interp, 0);
        stride = api.TensorDim(in_tensor, 1);
        if (stride <= 0 || stride > 16) stride = 3;
        in_type = api.TensorType(in_tensor);
        out_type = api.TensorType(out_tensor);
        in_q = api.TensorQuantizationParams(in_tensor);
        out_q = api.TensorQuantizationParams(out_tensor);

        if (fe_ready) {
            FrontendFreeStateContents(&fe_st);
            fe_ready = false;
        }
        if (!FrontendPopulateState(&fe_cfg, &fe_st, AUDIO_SAMPLE_FREQUENCY)) {
            std::fprintf(stderr, "[MWW] FrontendPopulateState failed\n");
            return false;
        }
        fe_ready = true;
        feat_accum.clear();
        feat_accum.reserve(static_cast<size_t>(stride) * PREPROCESSOR_FEATURE_SIZE);
        probs.clear();
        return true;
    }

    // Feed 160 samples (10 ms @ 16 kHz); returns sliding-window mean prob or -1 if not invoked
    float process_10ms(const int16_t *samples, size_t &consumed_samples, double &invoke_us) {
        invoke_us = 0.0;
        consumed_samples = 0;
        FrontendOutput fo = FrontendProcessSamples(&fe_st, samples, SAMPLES_PER_CHUNK, &consumed_samples);
        if (fo.size != PREPROCESSOR_FEATURE_SIZE) {
            return -1.0f;
        }
        for (size_t i = 0; i < PREPROCESSOR_FEATURE_SIZE; ++i) {
            feat_accum.push_back(static_cast<float>(fo.values[i]) * FLOAT32_SCALE);
        }
        const size_t needed = static_cast<size_t>(stride) * PREPROCESSOR_FEATURE_SIZE;
        if (feat_accum.size() < needed) {
            return 0.0f;
        }

        struct timespec t0, t1;
        clock_gettime(CLOCK_MONOTONIC, &t0);

        if (in_type == 9) { // kTfLiteInt8
            int8_t qbuf[16 * PREPROCESSOR_FEATURE_SIZE];
            for (size_t i = 0; i < needed; ++i) {
                long v = std::lrintf(feat_accum[i] / in_q.scale + static_cast<float>(in_q.zero_point));
                if (v < -128) v = -128;
                if (v > 127) v = 127;
                qbuf[i] = static_cast<int8_t>(v);
            }
            api.TensorCopyFromBuffer(in_tensor, qbuf, needed * sizeof(int8_t));
        } else { // kTfLiteUInt8 (type == 3)
            uint8_t qbuf[16 * PREPROCESSOR_FEATURE_SIZE];
            for (size_t i = 0; i < needed; ++i) {
                long v = std::lrintf(feat_accum[i] / in_q.scale + static_cast<float>(in_q.zero_point));
                if (v < 0) v = 0;
                if (v > 255) v = 255;
                qbuf[i] = static_cast<uint8_t>(v);
            }
            api.TensorCopyFromBuffer(in_tensor, qbuf, needed * sizeof(uint8_t));
        }
        feat_accum.clear();

        if (api.InterpreterInvoke(interp) != 0) {
            std::fprintf(stderr, "[MWW] InterpreterInvoke failed\n");
            return 0.0f;
        }

        clock_gettime(CLOCK_MONOTONIC, &t1);
        invoke_us = (t1.tv_sec - t0.tv_sec) * 1e6 + (t1.tv_nsec - t0.tv_nsec) / 1e3;

        float prob = 0.0f;
        if (out_type == 9) {
            int8_t raw = 0;
            api.TensorCopyToBuffer(out_tensor, &raw, sizeof(raw));
            prob = (static_cast<float>(raw) - static_cast<float>(out_q.zero_point)) * out_q.scale;
        } else {
            uint8_t raw = 0;
            api.TensorCopyToBuffer(out_tensor, &raw, sizeof(raw));
            prob = (static_cast<float>(raw) - static_cast<float>(out_q.zero_point)) * out_q.scale;
        }

        probs.push_back(prob);
        if (probs.size() > window_size) {
            probs.pop_front();
        }
        if (probs.size() < window_size) {
            return 0.0f;
        }
        float sum = 0.0f;
        for (float p : probs) sum += p;
        return sum / static_cast<float>(probs.size());
    }

    ~WakeEngine() {
        if (fe_ready) FrontendFreeStateContents(&fe_st);
        if (interp) api.InterpreterDelete(interp);
        if (opts) api.OptionsDelete(opts);
        if (model) api.ModelDelete(model);
    }
};

int main(int argc, char **argv) {
    const char *model_path = (argc > 1) ? argv[1] : "/opt/mww/model/alexa.tflite";
    const char *so_path = (argc > 2) ? argv[2] : "/opt/mww/lib/libtensorflowlite_c.so";

    const float cutoff = env_float("KWS_CUTOFF", 0.90f);
    const int win_size = env_int("KWS_WINDOW", 5);
    const float gain = env_float("KWS_GAIN", 1.0f);
    const int threads = env_int("KWS_THREADS", 1);
    const int cooldown_ms = env_int("KWS_COOLDOWN_MS", 1500);
    const int pause_reset_ms = env_int("KWS_PAUSE_RESET_MS", 400);
    const int debug = env_int("KWS_DEBUG", 0);
    // Calibration telemetry. Off unless the marker file exists, so the shipped
    // behaviour is unchanged: it only adds stderr lines, never detections.
    const float report_floor = env_float("KWS_REPORT_FLOOR", 0.15f);
    // The marker lives on the writable rootfs so a calibration session survives
    // a reboot; /tmp is a tmpfs and would be wiped. KWS_REPORT_FLOOR=0 disables
    // the whole thing regardless of the marker.
    const bool report_peak =
        report_floor > 0.0f &&
        (::access("/etc/xiaozhi/kws-report", F_OK) == 0 ||
         ::access("/tmp/clova-kws-report", F_OK) == 0);
    float excursion_peak = 0.0f;
    bool in_excursion = false;
    const char *wake_name = std::getenv("KWS_NAME");
    if (!wake_name || !*wake_name) wake_name = "ALEXA";

    WakeEngine eng;
    if (!eng.init(so_path, model_path, threads, static_cast<size_t>(win_size))) {
        return 1;
    }

    std::fprintf(stderr,
                 "[MWW] Ready: model=%s wake=%s stride=%d in_type=%d out_type=%d "
                 "cutoff=%.2f window=%d gain=%.2f threads=%d\n",
                 model_path, wake_name, eng.stride, eng.in_type, eng.out_type,
                 cutoff, win_size, gain, threads);
    std::fflush(stderr);

    // Line-buffered stdout so xiaozhi-clova bufio.Scanner receives WAKE: immediately
    std::setvbuf(stdout, nullptr, _IOLBF, 0);

    std::vector<int16_t> pcm_buf;
    pcm_buf.reserve(4096);
    uint8_t raw_in[3840];
    uint8_t leftover_byte = 0;
    bool has_leftover = false;

    int64_t last_read_ms = monotonic_ms();
    int64_t last_wake_ms = 0;
    uint64_t total_samples = 0;
    uint64_t invoke_count = 0;
    double invoke_us_sum = 0.0;
    float max_prob_seen = 0.0f;

    while (true) {
        ssize_t n = ::read(STDIN_FILENO, raw_in, sizeof(raw_in));
        if (n <= 0) {
            break;
        }
        const int64_t now_ms = monotonic_ms();
        if (pause_reset_ms > 0 && (now_ms - last_read_ms) > pause_reset_ms) {
            // xiaozhi-clova paused feeding kws_stdin (during TTS playback or conversation);
            // reset streaming state so zero stale audio crosses session boundaries.
            eng.reset_state();
            pcm_buf.clear();
            has_leftover = false;
            if (report_peak && in_excursion) {
                std::fprintf(stderr, "[MWW] PEAK=%.3f cutoff=%.2f t=%.2fs (audio stopped)\n",
                             excursion_peak, cutoff,
                             static_cast<double>(total_samples) / AUDIO_SAMPLE_FREQUENCY);
                std::fflush(stderr);
                in_excursion = false;
                excursion_peak = 0.0f;
            }
            if (debug) {
                std::fprintf(stderr, "[MWW] pause gap=%lldms -> state reset\n",
                             static_cast<long long>(now_ms - last_read_ms));
                std::fflush(stderr);
            }
        }
        last_read_ms = now_ms;

        // Convert incoming S16_LE bytes into int16_t samples
        size_t pos = 0;
        if (has_leftover) {
            int16_t s = static_cast<int16_t>(
                static_cast<uint16_t>(leftover_byte) |
                (static_cast<uint16_t>(raw_in[0]) << 8));
            if (gain != 1.0f) {
                float scaled = static_cast<float>(s) * gain;
                if (scaled > 32767.0f) scaled = 32767.0f;
                if (scaled < -32768.0f) scaled = -32768.0f;
                s = static_cast<int16_t>(std::lrintf(scaled));
            }
            pcm_buf.push_back(s);
            has_leftover = false;
            pos = 1;
        }
        while (pos + 1 < static_cast<size_t>(n)) {
            int16_t s = static_cast<int16_t>(
                static_cast<uint16_t>(raw_in[pos]) |
                (static_cast<uint16_t>(raw_in[pos + 1]) << 8));
            if (gain != 1.0f) {
                float scaled = static_cast<float>(s) * gain;
                if (scaled > 32767.0f) scaled = 32767.0f;
                if (scaled < -32768.0f) scaled = -32768.0f;
                s = static_cast<int16_t>(std::lrintf(scaled));
            }
            pcm_buf.push_back(s);
            pos += 2;
        }
        if (pos < static_cast<size_t>(n)) {
            leftover_byte = raw_in[pos];
            has_leftover = true;
        }

        size_t offset = 0;
        while (pcm_buf.size() - offset >= SAMPLES_PER_CHUNK) {
            size_t consumed = 0;
            double inv_us = 0.0;
            float prob = eng.process_10ms(pcm_buf.data() + offset, consumed, inv_us);
            if (consumed == 0) {
                consumed = SAMPLES_PER_CHUNK;
            }
            offset += consumed;
            total_samples += consumed;

            if (inv_us > 0.0) {
                invoke_count++;
                invoke_us_sum += inv_us;
            }
            if (prob > max_prob_seen) {
                max_prob_seen = prob;
            }
            if (report_peak && prob >= 0.0f) {
                // One line per utterance: the peak of the same sliding-window
                // mean that the cutoff is compared against, so the numbers are
                // directly comparable to KWS_CUTOFF. Frames where the engine was
                // not invoked report a negative probability and are skipped, so
                // they cannot split one utterance into several excursions.
                if (prob >= report_floor) {
                    in_excursion = true;
                    if (prob > excursion_peak) {
                        excursion_peak = prob;
                    }
                } else if (in_excursion) {
                    std::fprintf(stderr, "[MWW] PEAK=%.3f cutoff=%.2f t=%.2fs\n",
                                 excursion_peak, cutoff,
                                 static_cast<double>(total_samples) / AUDIO_SAMPLE_FREQUENCY);
                    std::fflush(stderr);
                    in_excursion = false;
                    excursion_peak = 0.0f;
                }
            }
            if (debug >= 2 && prob >= 0.05f) {
                std::fprintf(stderr, "[MWW] t=%.2fs prob=%.3f inv=%.0fus\n",
                             static_cast<double>(total_samples) / AUDIO_SAMPLE_FREQUENCY,
                             prob, inv_us);
                std::fflush(stderr);
            }
            if (prob > cutoff) {
                const int64_t t_wake = monotonic_ms();
                if (last_wake_ms == 0 || (t_wake - last_wake_ms) >= cooldown_ms) {
                    last_wake_ms = t_wake;
                    std::fprintf(stdout, "WAKE:%s\n", wake_name);
                    std::fflush(stdout);
                    if (debug) {
                        std::fprintf(stderr, "[MWW] DETECTED WAKE:%s at t=%.2fs prob=%.3f (avg_inv=%.0fus)\n",
                                     wake_name,
                                     static_cast<double>(total_samples) / AUDIO_SAMPLE_FREQUENCY,
                                     prob,
                                     invoke_count ? (invoke_us_sum / invoke_count) : 0.0);
                        std::fflush(stderr);
                    }
                    eng.reset_state();
                    // Drop remaining buffered samples after detection to avoid immediate re-trigger
                    offset = pcm_buf.size();
                    break;
                }
            }
        }
        if (offset > 0) {
            pcm_buf.erase(pcm_buf.begin(), pcm_buf.begin() + static_cast<std::ptrdiff_t>(offset));
        }
    }

    if (report_peak && in_excursion) {
        std::fprintf(stderr, "[MWW] PEAK=%.3f cutoff=%.2f t=%.2fs (eof)\n",
                     excursion_peak, cutoff,
                     static_cast<double>(total_samples) / AUDIO_SAMPLE_FREQUENCY);
        std::fflush(stderr);
    }
    if (debug) {
        std::fprintf(stderr, "[MWW] EOF after %.2fs, max_prob=%.3f, invokes=%llu, avg_inv=%.1fus\n",
                     static_cast<double>(total_samples) / AUDIO_SAMPLE_FREQUENCY,
                     max_prob_seen,
                     static_cast<unsigned long long>(invoke_count),
                     invoke_count ? (invoke_us_sum / invoke_count) : 0.0);
    }
    return 0;
}

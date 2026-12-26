/*
 * clova_bt_eq_shared.c — Shared Realtime LADSPA v1.1 3-Band EQ + Soft-Limiter for Clova ON+ Bluetooth A2DP.
 * ABI-compatible drop-in for /opt/bt/lib/ladspa/clova_bt_eq.so (exact ports & label "clova_bt_eq").
 * Polls RAM-only /tmp/clova-mini-media-lab/eq.conf (~100ms) using GLIBC_2.17 open/read/close
 * so Bluetooth audio updates in realtime alongside Native Radio & YouTube with ZERO restart.
 */

#include <fcntl.h>
#include <math.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#ifndef M_PI
#define M_PI 3.14159265358979323846
#endif

#define SHARED_EQ_PATH "/tmp/clova-mini-media-lab/eq.conf"

typedef float LADSPA_Data;
typedef int LADSPA_Properties;
typedef int LADSPA_PortDescriptor;
typedef int LADSPA_PortRangeHintDescriptor;
typedef void *LADSPA_Handle;

#define LADSPA_PROPERTY_HARD_RT_CAPABLE 0x4
#define LADSPA_PORT_INPUT   0x1
#define LADSPA_PORT_OUTPUT  0x2
#define LADSPA_PORT_CONTROL 0x4
#define LADSPA_PORT_AUDIO   0x8
#define LADSPA_HINT_BOUNDED_BELOW 0x1
#define LADSPA_HINT_BOUNDED_ABOVE 0x2

typedef struct {
    LADSPA_PortRangeHintDescriptor HintDescriptor;
    LADSPA_Data LowerBound;
    LADSPA_Data UpperBound;
} LADSPA_PortRangeHint;

typedef struct _LADSPA_Descriptor {
    unsigned long UniqueID;
    const char *Label;
    LADSPA_Properties Properties;
    const char *Name;
    const char *Maker;
    const char *Copyright;
    unsigned long PortCount;
    const LADSPA_PortDescriptor *PortDescriptors;
    const char *const *PortNames;
    const LADSPA_PortRangeHint *PortRangeHints;
    void *ImplementationData;
    LADSPA_Handle (*instantiate)(const struct _LADSPA_Descriptor *Descriptor, unsigned long SampleRate);
    void (*connect_port)(LADSPA_Handle Instance, unsigned long Port, LADSPA_Data *DataLocation);
    void (*activate)(LADSPA_Handle Instance);
    void (*run)(LADSPA_Handle Instance, unsigned long SampleCount);
    void (*run_adding)(LADSPA_Handle Instance, unsigned long SampleCount);
    void (*set_run_adding_gain)(LADSPA_Handle Instance, LADSPA_Data Gain);
    void (*deactivate)(LADSPA_Handle Instance);
    void (*cleanup)(LADSPA_Handle Instance);
} LADSPA_Descriptor;

enum {
    PORT_IN_L = 0,
    PORT_IN_R,
    PORT_OUT_L,
    PORT_OUT_R,
    PORT_BASS_DB,
    PORT_PUNCH_DB,
    PORT_TREBLE_DB,
    PORT_GAIN_DB,
    PORT_COUNT
};

typedef struct {
    float b0, b1, b2, a1, a2;
    float z1, z2;
} Biquad;

static inline float biquad_step(Biquad *q, float x) {
    float y = q->b0 * x + q->z1;
    q->z1 = q->b1 * x - q->a1 * y + q->z2;
    q->z2 = q->b2 * x - q->a2 * y;
    return y;
}

static void biquad_reset(Biquad *q) { q->z1 = 0.0f; q->z2 = 0.0f; }

static void biquad_highpass(Biquad *q, float fs, float f0, float Q) {
    float w0 = 2.0f * (float)M_PI * f0 / fs;
    float cw = cosf(w0), sw = sinf(w0);
    float alpha = sw / (2.0f * Q);
    float a0 = 1.0f + alpha;
    q->b0 = ((1.0f + cw) * 0.5f) / a0;
    q->b1 = (-(1.0f + cw)) / a0;
    q->b2 = ((1.0f + cw) * 0.5f) / a0;
    q->a1 = (-2.0f * cw) / a0;
    q->a2 = (1.0f - alpha) / a0;
}

static void biquad_lowshelf(Biquad *q, float fs, float f0, float S, float dB) {
    float A = powf(10.0f, dB / 40.0f);
    float w0 = 2.0f * (float)M_PI * f0 / fs;
    float cw = cosf(w0), sw = sinf(w0);
    float alpha = (sw * 0.5f) * sqrtf((A + 1.0f / A) * (1.0f / S - 1.0f) + 2.0f);
    float two_sqrtA_alpha = 2.0f * sqrtf(A) * alpha;
    float a0 = (A + 1.0f) + (A - 1.0f) * cw + two_sqrtA_alpha;
    q->b0 = (A * ((A + 1.0f) - (A - 1.0f) * cw + two_sqrtA_alpha)) / a0;
    q->b1 = (2.0f * A * ((A - 1.0f) - (A + 1.0f) * cw)) / a0;
    q->b2 = (A * ((A + 1.0f) - (A - 1.0f) * cw - two_sqrtA_alpha)) / a0;
    q->a1 = (-2.0f * ((A - 1.0f) + (A + 1.0f) * cw)) / a0;
    q->a2 = ((A + 1.0f) + (A - 1.0f) * cw - two_sqrtA_alpha) / a0;
}

static void biquad_peaking(Biquad *q, float fs, float f0, float Q, float dB) {
    float A = powf(10.0f, dB / 40.0f);
    float w0 = 2.0f * (float)M_PI * f0 / fs;
    float cw = cosf(w0), sw = sinf(w0);
    float alpha = sw / (2.0f * Q);
    float a0 = 1.0f + alpha / A;
    q->b0 = (1.0f + alpha * A) / a0;
    q->b1 = (-2.0f * cw) / a0;
    q->b2 = (1.0f - alpha * A) / a0;
    q->a1 = (-2.0f * cw) / a0;
    q->a2 = (1.0f - alpha / A) / a0;
}

static void biquad_highshelf(Biquad *q, float fs, float f0, float S, float dB) {
    float A = powf(10.0f, dB / 40.0f);
    float w0 = 2.0f * (float)M_PI * f0 / fs;
    float cw = cosf(w0), sw = sinf(w0);
    float alpha = (sw * 0.5f) * sqrtf((A + 1.0f / A) * (1.0f / S - 1.0f) + 2.0f);
    float two_sqrtA_alpha = 2.0f * sqrtf(A) * alpha;
    float a0 = (A + 1.0f) - (A - 1.0f) * cw + two_sqrtA_alpha;
    q->b0 = (A * ((A + 1.0f) + (A - 1.0f) * cw + two_sqrtA_alpha)) / a0;
    q->b1 = (-2.0f * A * ((A - 1.0f) + (A + 1.0f) * cw)) / a0;
    q->b2 = (A * ((A + 1.0f) + (A - 1.0f) * cw - two_sqrtA_alpha)) / a0;
    q->a1 = (2.0f * ((A - 1.0f) - (A + 1.0f) * cw)) / a0;
    q->a2 = ((A + 1.0f) - (A - 1.0f) * cw - two_sqrtA_alpha) / a0;
}

static inline float soft_limit(float x) {
    const float knee = 0.78f;
    const float head = 0.20f;
    if (x > knee)  return knee + head * tanhf((x - knee) / head);
    if (x < -knee) return -knee - head * tanhf((-x - knee) / head);
    return x;
}

static float clampf(float v, float lo, float hi) {
    if (v < lo) return lo;
    if (v > hi) return hi;
    return v;
}

/* Simple zero-locale parser to avoid sscanf/strtod glibc version drift */
static int parse_shared_line(const char *buf, unsigned long *gen, int *en, float *b, float *m, float *t) {
    char *p = (char *)buf;
    char *next = NULL;
    *gen = strtoul(p, &next, 10);
    if (next == p) return 0;
    p = next;
    *en = (int)strtol(p, &next, 10);
    if (next == p) return 0;
    p = next;
    *b = strtof(p, &next);
    if (next == p) return 0;
    p = next;
    *m = strtof(p, &next);
    if (next == p) return 0;
    p = next;
    *t = strtof(p, &next);
    if (next == p) return 0;
    return 1;
}

typedef struct {
    float fs;
    LADSPA_Data *in_l, *in_r, *out_l, *out_r;
    LADSPA_Data *p_bass, *p_punch, *p_treble, *p_gain;

    int shared_active;
    int enabled;
    unsigned long shared_gen;
    unsigned long samples_since_poll;
    float cur_bass, cur_mid, cur_treble, gain_lin;

    Biquad hpf;
    Biquad lowshelf;
    Biquad midpeak;
    Biquad highshelf;
} ClovaSharedEQ;

static void update_shared_coeffs(ClovaSharedEQ *eq, int enabled, float bass, float mid, float treble, float extra_gain) {
    eq->enabled = enabled;
    eq->cur_bass = bass;
    eq->cur_mid = mid;
    eq->cur_treble = treble;
    float maxb = 0.0f;
    if (bass > maxb) maxb = bass;
    if (mid > maxb) maxb = mid;
    if (treble > maxb) maxb = treble;
    float gain_db = -0.35f * maxb + extra_gain;
    eq->gain_lin = powf(10.0f, gain_db / 20.0f);
    biquad_highpass(&eq->hpf, eq->fs, 45.0f, 0.7071f);
    biquad_lowshelf(&eq->lowshelf, eq->fs, 125.0f, 0.85f, bass);
    biquad_peaking(&eq->midpeak, eq->fs, 1000.0f, 1.0f, mid);
    biquad_highshelf(&eq->highshelf, eq->fs, 7000.0f, 0.80f, treble);
}

static void poll_shared_eq(ClovaSharedEQ *eq) {
    int fd = open(SHARED_EQ_PATH, O_RDONLY);
    if (fd < 0) {
        eq->shared_active = 0;
        return;
    }
    char buf[128];
    ssize_t n = read(fd, buf, sizeof(buf) - 1);
    close(fd);
    if (n <= 0) return;
    buf[n] = '\0';

    unsigned long gen = 0;
    int en = 1;
    float b = 0, m = 0, t = 0;
    if (!parse_shared_line(buf, &gen, &en, &b, &m, &t)) return;
    b = clampf(b, -12.0f, 12.0f);
    m = clampf(m, -12.0f, 12.0f);
    t = clampf(t, -12.0f, 12.0f);
    if (!eq->shared_active || gen != eq->shared_gen) {
        eq->shared_active = 1;
        eq->shared_gen = gen;
        /* Keep +1.5dB gentle BT makeup gain so BT loudness matches native media without clipping */
        update_shared_coeffs(eq, en ? 1 : 0, b, m, t, 1.5f);
    }
}

static LADSPA_Handle eq_instantiate(const LADSPA_Descriptor *d, unsigned long sr) {
    (void)d;
    ClovaSharedEQ *eq = (ClovaSharedEQ *)calloc(1, sizeof(ClovaSharedEQ));
    if (!eq) return NULL;
    eq->fs = (sr > 0) ? (float)sr : 44100.0f;
    update_shared_coeffs(eq, 1, 6.5f, -0.5f, 1.5f, 1.5f);
    poll_shared_eq(eq);
    return (LADSPA_Handle)eq;
}

static void eq_connect_port(LADSPA_Handle inst, unsigned long port, LADSPA_Data *data) {
    ClovaSharedEQ *eq = (ClovaSharedEQ *)inst;
    switch (port) {
        case PORT_IN_L:      eq->in_l = data; break;
        case PORT_IN_R:      eq->in_r = data; break;
        case PORT_OUT_L:     eq->out_l = data; break;
        case PORT_OUT_R:     eq->out_r = data; break;
        case PORT_BASS_DB:   eq->p_bass = data; break;
        case PORT_PUNCH_DB:  eq->p_punch = data; break;
        case PORT_TREBLE_DB: eq->p_treble = data; break;
        case PORT_GAIN_DB:   eq->p_gain = data; break;
        default: break;
    }
}

static void eq_activate(LADSPA_Handle inst) {
    ClovaSharedEQ *eq = (ClovaSharedEQ *)inst;
    biquad_reset(&eq->hpf);
    biquad_reset(&eq->lowshelf);
    biquad_reset(&eq->midpeak);
    biquad_reset(&eq->highshelf);
    poll_shared_eq(eq);
}

static void eq_run(LADSPA_Handle inst, unsigned long count) {
    ClovaSharedEQ *eq = (ClovaSharedEQ *)inst;
    eq->samples_since_poll += count;
    if (eq->samples_since_poll >= 4410) { /* ~92-100ms */
        eq->samples_since_poll = 0;
        poll_shared_eq(eq);
    }

    const float *in_l = eq->in_l;
    const float *in_r = eq->in_r;
    float *out_l = eq->out_l;
    float *out_r = eq->out_r;

    if (!eq->enabled) {
        for (unsigned long i = 0; i < count; i++) {
            float x = 0.5f * (in_l[i] + in_r[i]);
            out_l[i] = x;
            out_r[i] = x;
        }
        return;
    }

    float glin = eq->gain_lin;
    for (unsigned long i = 0; i < count; i++) {
        float x = 0.5f * (in_l[i] + in_r[i]);
        x = biquad_step(&eq->hpf, x);
        x = biquad_step(&eq->lowshelf, x);
        x = biquad_step(&eq->midpeak, x);
        x = biquad_step(&eq->highshelf, x);
        x = soft_limit(x * glin);
        out_l[i] = x;
        out_r[i] = x;
    }
}

static void eq_cleanup(LADSPA_Handle inst) { free(inst); }

static const LADSPA_PortDescriptor port_descs[PORT_COUNT] = {
    LADSPA_PORT_INPUT  | LADSPA_PORT_AUDIO,
    LADSPA_PORT_INPUT  | LADSPA_PORT_AUDIO,
    LADSPA_PORT_OUTPUT | LADSPA_PORT_AUDIO,
    LADSPA_PORT_OUTPUT | LADSPA_PORT_AUDIO,
    LADSPA_PORT_INPUT  | LADSPA_PORT_CONTROL,
    LADSPA_PORT_INPUT  | LADSPA_PORT_CONTROL,
    LADSPA_PORT_INPUT  | LADSPA_PORT_CONTROL,
    LADSPA_PORT_INPUT  | LADSPA_PORT_CONTROL,
};

static const char *const port_names[PORT_COUNT] = {
    "Input L", "Input R", "Output L", "Output R",
    "Bass Shelf dB", "Bass Punch dB", "Treble Shelf dB", "Makeup Gain dB",
};

static const LADSPA_PortRangeHint port_hints[PORT_COUNT] = {
    { 0, 0.0f, 0.0f }, { 0, 0.0f, 0.0f }, { 0, 0.0f, 0.0f }, { 0, 0.0f, 0.0f },
    { LADSPA_HINT_BOUNDED_BELOW | LADSPA_HINT_BOUNDED_ABOVE, -12.0f, 15.0f },
    { LADSPA_HINT_BOUNDED_BELOW | LADSPA_HINT_BOUNDED_ABOVE, -12.0f, 12.0f },
    { LADSPA_HINT_BOUNDED_BELOW | LADSPA_HINT_BOUNDED_ABOVE, -12.0f, 12.0f },
    { LADSPA_HINT_BOUNDED_BELOW | LADSPA_HINT_BOUNDED_ABOVE, -12.0f, 12.0f },
};

static const LADSPA_Descriptor eq_desc = {
    .UniqueID = 0x434C5601UL,
    .Label = "clova_bt_eq",
    .Properties = LADSPA_PROPERTY_HARD_RT_CAPABLE,
    .Name = "Clova ON+ Shared Realtime 3-Band EQ",
    .Maker = "Clova-Xiaozhi",
    .Copyright = "MIT",
    .PortCount = PORT_COUNT,
    .PortDescriptors = port_descs,
    .PortNames = port_names,
    .PortRangeHints = port_hints,
    .instantiate = eq_instantiate,
    .connect_port = eq_connect_port,
    .activate = eq_activate,
    .run = eq_run,
    .cleanup = eq_cleanup,
};

const LADSPA_Descriptor *ladspa_descriptor(unsigned long index) {
    return (index == 0) ? &eq_desc : NULL;
}

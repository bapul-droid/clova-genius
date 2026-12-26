// SPDX-License-Identifier: MIT
/*
 * pcm2opus — Streaming raw 16 kHz mono S16LE PCM -> length-prefixed Opus frames.
 *
 * Wire format on stdout (matching Clova Genius runtime-src/main.go):
 *   repeated [ uint16_le payload_len ][ payload_len bytes of raw Opus packet ]
 *
 * Encoder settings:
 *   - 16000 Hz, 1 channel, OPUS_APPLICATION_VOIP
 *   - 60 ms frames (960 samples = 1920 bytes PCM per read)
 *   - Bitrate 24000 bps, complexity 5
 */

#include <stdint.h>
#include <stdio.h>
#include <opus/opus.h>

#define SAMPLE_RATE 16000
#define CHANNELS    1
#define FRAME_SIZE  960
#define MAX_PACKET  1500

int main(void) {
    int err = 0;
    OpusEncoder *enc = opus_encoder_create(SAMPLE_RATE, CHANNELS, OPUS_APPLICATION_VOIP, &err);
    if (!enc || err != OPUS_OK) {
        fprintf(stderr, "opus_encoder_create failed: %d\n", err);
        return 1;
    }

    opus_encoder_ctl(enc, OPUS_SET_BITRATE(24000));
    opus_encoder_ctl(enc, OPUS_SET_COMPLEXITY(5));

    int16_t pcm[FRAME_SIZE];
    unsigned char out[MAX_PACKET];

    while (fread(pcm, sizeof(int16_t), FRAME_SIZE, stdin) == FRAME_SIZE) {
        int n = opus_encode(enc, pcm, FRAME_SIZE, out, MAX_PACKET);
        if (n <= 0) {
            continue;
        }
        uint16_t len = (uint16_t)n;
        if (fwrite(&len, sizeof(len), 1, stdout) != 1) {
            break;
        }
        if (fwrite(out, 1, len, stdout) != len) {
            break;
        }
        fflush(stdout);
    }

    opus_encoder_destroy(enc);
    return 0;
}

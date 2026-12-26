// SPDX-License-Identifier: MIT
/*
 * opus2pcm — Streaming length-prefixed Opus frames -> 48 kHz stereo S16LE PCM.
 *
 * Wire format on stdin (matching Clova Genius runtime-src/main.go & ogg_media.go):
 *   repeated [ uint16_le payload_len (1..1500) ][ payload_len bytes of raw Opus packet ]
 *
 * Output on stdout:
 *   48000 Hz stereo (L=R duplicated mono decode) signed 16-bit little-endian PCM.
 */

#include <stdint.h>
#include <stdio.h>
#include <opus/opus.h>

#define SAMPLE_RATE  48000
#define CHANNELS     1
#define MAX_FRAME    5760
#define MAX_PACKET   1500

int main(void) {
    int err = 0;
    OpusDecoder *dec = opus_decoder_create(SAMPLE_RATE, CHANNELS, &err);
    if (!dec || err != OPUS_OK) {
        fprintf(stderr, "opus_decoder_create failed: %d\n", err);
        return 1;
    }

    unsigned char inbuf[MAX_PACKET];
    int16_t mono[MAX_FRAME];
    int16_t stereo[MAX_FRAME * 2];
    uint16_t len = 0;

    while (fread(&len, sizeof(len), 1, stdin) == 1) {
        if (len == 0 || len > MAX_PACKET) {
            continue;
        }
        if (fread(inbuf, 1, len, stdin) != len) {
            break;
        }
        int n = opus_decode(dec, inbuf, (opus_int32)len, mono, MAX_FRAME, 0);
        if (n <= 0) {
            continue;
        }
        for (int i = 0; i < n; i++) {
            stereo[i * 2]     = mono[i];
            stereo[i * 2 + 1] = mono[i];
        }
        if (fwrite(stereo, sizeof(int16_t) * 2, (size_t)n, stdout) != (size_t)n) {
            break;
        }
        fflush(stdout);
    }

    opus_decoder_destroy(dec);
    return 0;
}

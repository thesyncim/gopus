/* Stateful public decoder oracle.
 *
 * Replays programs of decode, FEC, concealment and reset calls through one
 * OpusDecoder or OpusMSDecoder each, and reports the return code, the public
 * getters and the PCM after every step.
 *
 * Input (little-endian):
 *   "GSQI", version u32 = 1, program_count u32, total_step_count u32
 *   program: multistream u32, sample_rate u32, channels u32, streams u32,
 *            coupled u32, gain i32, step_count u32, mapping[channels] bytes
 *   step:    op u32 (0 decode, 1 decode with FEC, 2 reset), format u32
 *            (0 float32, 1 int16, 2 int24), frame_size u32, packet_len u32,
 *            packet[packet_len] bytes (packet_len 0 conceals)
 * Output:
 *   "GSQO", version u32 = 1, total_step_count u32
 *   step:    code i32, final_range u32, last_packet_duration i32,
 *            bandwidth i32, pitch i32 (0 for multistream), pcm_bytes u32, pcm
 */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#ifdef _WIN32
#include <fcntl.h>
#include <io.h>
#endif

#include "opus.h"
#include "opus_multistream.h"

enum { OP_DECODE = 0, OP_FEC = 1, OP_RESET = 2 };
enum { FORMAT_FLOAT32 = 0, FORMAT_INT16 = 1, FORMAT_INT24 = 2 };

#define MAX_PACKET 65536
#define MAX_FRAME_SIZE 48000

static unsigned char packet[MAX_PACKET];

static int read_exact(void *dst, size_t n) { return fread(dst, 1, n, stdin) == n; }
static int write_exact(const void *src, size_t n) { return fwrite(src, 1, n, stdout) == n; }

static int read_u32(uint32_t *out) {
  unsigned char b[4];
  if (!read_exact(b, 4)) return 0;
  *out = (uint32_t)b[0] | ((uint32_t)b[1] << 8) | ((uint32_t)b[2] << 16) | ((uint32_t)b[3] << 24);
  return 1;
}

static int write_u32(uint32_t v) {
  unsigned char b[4];
  b[0] = (unsigned char)v;
  b[1] = (unsigned char)(v >> 8);
  b[2] = (unsigned char)(v >> 16);
  b[3] = (unsigned char)(v >> 24);
  return write_exact(b, 4);
}

/* Both decoder types accept the same generic decoder controls. */
#define CTL(...) (ms != NULL ? opus_multistream_decoder_ctl(ms, __VA_ARGS__) : opus_decoder_ctl(dec, __VA_ARGS__))

static int run_step(OpusDecoder *dec, OpusMSDecoder *ms, uint32_t channels) {
  uint32_t op, format, frame_size, len;
  const unsigned char *data;
  void *pcm;
  int code, ok, fec;
  size_t bytes = 0;
  opus_uint32 range = 0;
  opus_int32 duration = 0, bandwidth = 0, pitch = 0;

  if (!read_u32(&op) || !read_u32(&format) || !read_u32(&frame_size) || !read_u32(&len) ||
      op > OP_RESET || format > FORMAT_INT24 || frame_size > MAX_FRAME_SIZE || len > MAX_PACKET ||
      (op == OP_FEC && ms != NULL) || !read_exact(packet, len)) return 0;
  data = len > 0 ? packet : NULL;
  fec = op == OP_FEC;
  pcm = calloc((size_t)frame_size * channels + 1, 4);
  if (pcm == NULL) return 0;

  if (op == OP_RESET) {
    code = CTL(OPUS_RESET_STATE);
  } else if (ms != NULL) {
    if (format == FORMAT_INT16) code = opus_multistream_decode(ms, data, (opus_int32)len, (opus_int16 *)pcm, (int)frame_size, 0);
    else if (format == FORMAT_INT24) code = opus_multistream_decode24(ms, data, (opus_int32)len, (opus_int32 *)pcm, (int)frame_size, 0);
    else code = opus_multistream_decode_float(ms, data, (opus_int32)len, (float *)pcm, (int)frame_size, 0);
  } else {
    if (format == FORMAT_INT16) code = opus_decode(dec, data, (opus_int32)len, (opus_int16 *)pcm, (int)frame_size, fec);
    else if (format == FORMAT_INT24) code = opus_decode24(dec, data, (opus_int32)len, (opus_int32 *)pcm, (int)frame_size, fec);
    else code = opus_decode_float(dec, data, (opus_int32)len, (float *)pcm, (int)frame_size, fec);
  }
  if (code > 0) bytes = (size_t)code * channels * (format == FORMAT_INT16 ? 2 : 4);

  ok = CTL(OPUS_GET_FINAL_RANGE(&range)) == OPUS_OK &&
       CTL(OPUS_GET_LAST_PACKET_DURATION(&duration)) == OPUS_OK &&
       CTL(OPUS_GET_BANDWIDTH(&bandwidth)) == OPUS_OK &&
       (ms != NULL || opus_decoder_ctl(dec, OPUS_GET_PITCH(&pitch)) == OPUS_OK) &&
       write_u32((uint32_t)code) && write_u32(range) && write_u32((uint32_t)duration) &&
       write_u32((uint32_t)bandwidth) && write_u32((uint32_t)pitch) && write_u32((uint32_t)bytes) &&
       write_exact(pcm, bytes);
  free(pcm);
  return ok;
}

static int run_program(uint32_t *remaining) {
  uint32_t multistream, rate, channels, streams, coupled, gain, steps, i;
  unsigned char mapping[255];
  OpusDecoder *dec = NULL;
  OpusMSDecoder *ms = NULL;
  int err = OPUS_OK, ok = 1;

  if (!read_u32(&multistream) || !read_u32(&rate) || !read_u32(&channels) || !read_u32(&streams) ||
      !read_u32(&coupled) || !read_u32(&gain) || !read_u32(&steps) ||
      channels == 0 || channels > 255 || steps > *remaining || !read_exact(mapping, channels)) return 0;
  *remaining -= steps;
  if (multistream) ms = opus_multistream_decoder_create((opus_int32)rate, (int)channels, (int)streams, (int)coupled, mapping, &err);
  else dec = opus_decoder_create((opus_int32)rate, (int)channels, &err);
  if (err != OPUS_OK || (ms == NULL && dec == NULL)) return 0;
  ok = CTL(OPUS_SET_GAIN((opus_int32)gain)) == OPUS_OK;
  for (i = 0; ok && i < steps; i++) ok = run_step(dec, ms, channels);
  if (ms != NULL) opus_multistream_decoder_destroy(ms);
  if (dec != NULL) opus_decoder_destroy(dec);
  return ok;
}

int main(void) {
  char magic[4];
  uint32_t version, programs, steps, i;
#ifdef _WIN32
  if (_setmode(_fileno(stdin), _O_BINARY) == -1 || _setmode(_fileno(stdout), _O_BINARY) == -1) return 1;
#endif
  if (!read_exact(magic, 4) || memcmp(magic, "GSQI", 4) != 0 || !read_u32(&version) || version != 1 ||
      !read_u32(&programs) || !read_u32(&steps)) {
    fprintf(stderr, "invalid decoder sequence header\n");
    return 1;
  }
  if (!write_exact("GSQO", 4) || !write_u32(1) || !write_u32(steps)) return 1;
  for (i = 0; i < programs; i++) {
    if (!run_program(&steps)) {
      fprintf(stderr, "decoder sequence program %u failed\n", i);
      return 1;
    }
  }
  if (steps != 0) {
    fprintf(stderr, "decoder sequence header counts %u extra steps\n", steps);
    return 1;
  }
  return fflush(stdout) == 0 ? 0 : 1;
}

/*
 * test_notice - NOTICE pushes against a live server: the decoder, a notice that is current when the client asks, a
 * client that did not ask, and a notice sent while connected. The server's Go test (TestCClientNotice) sets a notice
 * before it starts this, and sends a second one, "live", when this prints "ready":
 *
 *   test_notice <port>
 */
#include "psnr.h"

#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#ifdef _WIN32
#  include <windows.h>
#  define sleep_ms(n) Sleep(n)
#else
#  include <unistd.h>
#  define sleep_ms(n) usleep((n) * 1000)
#endif

#define COMM "NPWR00001_00"
#define CURRENT "Server restarting in 5 minutes for an update"

static int parses(uint8_t type, const uint8_t* data, uint32_t len, psnr_notice* n)
{
    psnr_msg m;
    m.type = type;
    m.req = 0;
    m.data = (uint8_t*)data;
    m.len = len;
    return psnr_notice_parse(&m, n);
}

static void decoder_tests(void)
{
    uint8_t b[4 + 2 + PSNR_NOTICE_MAX + 2];
    psnr_notice n;
    psnr_put32(b, 300);
    psnr_put16(b + 4, 2);
    memcpy(b + 6, "hi", 2);
    assert(parses(PSNR_NOTICE, b, 8, &n) && n.seconds == 300 && n.text_len == 2 && memcmp(n.text, "hi", 2) == 0);
    assert(!parses(PSNR_ROOM_DATA, b, 8, &n));    /* another type */
    assert(!parses(PSNR_NOTICE, b, 7, &n));       /* text cut short */
    assert(!parses(PSNR_NOTICE, b, 9, &n));       /* a byte left over */
    assert(!parses(PSNR_NOTICE, b, 3, &n));       /* no room for seconds */
    assert(!parses(PSNR_NOTICE, b, 5, &n));       /* no room for the length */
    psnr_put16(b + 4, 0);
    assert(!parses(PSNR_NOTICE, b, 6, &n));       /* empty text */
    memset(b + 6, 'x', PSNR_NOTICE_MAX + 1);
    psnr_put16(b + 4, PSNR_NOTICE_MAX);
    assert(parses(PSNR_NOTICE, b, 6 + PSNR_NOTICE_MAX, &n) && n.text_len == PSNR_NOTICE_MAX);
    psnr_put16(b + 4, PSNR_NOTICE_MAX + 1);
    assert(!parses(PSNR_NOTICE, b, 6 + PSNR_NOTICE_MAX + 1, &n));   /* over the limit */
}

/* GET_CAPS with or without the want field; returns the CAPS bits. */
static uint32_t caps(psnr_client* c, int with_want, uint32_t want)
{
    uint8_t body[4];
    psnr_msg m;
    psnr_caps cp;
    uint32_t bits;
    psnr_put32(body, want);
    assert(psnr_call(c, PSNR_GET_CAPS, with_want ? body : NULL, with_want ? 4 : 0, &m, 2000) == 1);
    assert(psnr_caps_parse(&m, &cp));
    bits = cp.bits;
    psnr_msg_free(&m);
    return bits;
}

/* Polls c for up to ms milliseconds for a NOTICE; 1 with *text and *seconds filled, 0 if none came. Other pushes are
 * skipped. */
static int wait_notice(psnr_client* c, int ms, char* text, uint32_t* seconds)
{
    psnr_msg m;
    psnr_notice n;
    for (; ms > 0; ms -= 10) {
        int r = psnr_poll(c, &m);
        assert(r >= 0);
        if (r == 0) {
            sleep_ms(10);
            continue;
        }
        if (m.type == PSNR_NOTICE) {
            assert(psnr_notice_parse(&m, &n));
            memcpy(text, n.text, n.text_len);
            text[n.text_len] = 0;
            *seconds = n.seconds;
            psnr_msg_free(&m);
            return 1;
        }
        psnr_msg_free(&m);
    }
    return 0;
}

int main(int argc, char** argv)
{
    uint16_t port = (uint16_t)(argc > 1 ? atoi(argv[1]) : 36100);
    uint32_t ida, idb, seconds = 0;
    uint8_t ip[4];
    char text[PSNR_NOTICE_MAX + 1];
    psnr_client *a, *b;

    decoder_tests();
    a = psnr_connect("127.0.0.1", port, COMM, "alice", 0, &ida, ip);
    b = psnr_connect("127.0.0.1", port, COMM, "bob", 0, &idb, ip);
    assert(a && b);

    /* alice asks and gets the current notice, already queued when the CAPS reply is read */
    assert(PSNR_CAP_NOTICE == 0x200u);    /* CAPS bit 9 on the wire */
    assert(caps(a, 1, PSNR_WANT_NOTICE) & PSNR_CAP_NOTICE);
    assert(wait_notice(a, 10, text, &seconds));
    assert(strcmp(text, CURRENT) == 0 && seconds > 0 && seconds <= 300);

    /* bob asks for nothing: no notice, before or after */
    assert(caps(b, 0, 0) & PSNR_CAP_NOTICE);
    assert(!wait_notice(b, 200, text, &seconds));

    printf("ready\n");
    fflush(stdout);
    assert(wait_notice(a, 5000, text, &seconds));
    assert(strcmp(text, "live") == 0 && seconds == 0);
    assert(!wait_notice(b, 300, text, &seconds));

    psnr_close(a);
    psnr_close(b);
    printf("notice test passed\n");
    return 0;
}

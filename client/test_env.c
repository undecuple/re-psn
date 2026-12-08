/*
 * test_env - the helpers that read what the desktop app gives a game on Play: psnr_server_parse, psnr_title_parse and
 * psnr_room_parse on valid, edge and invalid values, and psnr_env_server, psnr_env_title and psnr_env_room on set, empty
 * and unset variables. It needs no server; the server's Go test (TestCClientEnv) builds and runs it:
 *
 *   test_env
 */
#include "psnr.h"

#include <assert.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* Set (value non-NULL) or remove a variable in this process. */
static void put_env(const char* name, const char* value)
{
#ifdef _WIN32
    static char buf[3][512];   /* _putenv may keep the string */
    static int next;
    char* b = buf[next++ % 3];
    int r;
    snprintf(b, sizeof buf[0], "%s=%s", name, value ? value : "");   /* "NAME=" removes it */
    r = _putenv(b);
#else
    int r = value ? setenv(name, value, 1) : unsetenv(name);
#endif
    if (r != 0) { fprintf(stderr, "cannot set %s\n", name); exit(1); }
}

/* psnr_server_parse into a fresh buffer of host_size bytes; the outputs stay untouched unless it returns 1. */
static int server(const char* s, size_t host_size, char* host, uint16_t* port)
{
    char buf[PSNR_HOST_MAX + 8];
    uint16_t p = 7;
    int r;
    assert(host_size <= sizeof buf);
    memset(buf, '#', sizeof buf);
    r = psnr_server_parse(s, buf, host_size, &p);
    if (r != 1) {
        size_t i;
        for (i = 0; i < sizeof buf; i++) assert(buf[i] == '#');
        assert(p == 7);
        return r;
    }
    if (host) memcpy(host, buf, strlen(buf) + 1);
    if (port) *port = p;
    return r;
}

static int server_ok(const char* s, const char* want_host, uint16_t want_port)
{
    char host[PSNR_HOST_MAX + 8];
    uint16_t port = 0;
    return server(s, PSNR_HOST_MAX + 1, host, &port) == 1 && strcmp(host, want_host) == 0 && port == want_port;
}

static int bad_server(const char* s) { return server(s, PSNR_HOST_MAX + 1, NULL, NULL) == -1; }

static void server_tests(void)
{
    char name[PSNR_HOST_MAX + 8];
    char value[PSNR_HOST_MAX + 16];
    char host[PSNR_HOST_MAX + 8];
    uint16_t port = 0;
    int i;

    assert(server(NULL, PSNR_HOST_MAX + 1, NULL, NULL) == 0);
    assert(server("", PSNR_HOST_MAX + 1, NULL, NULL) == 0);

    /* what the app writes: host:port, the port written out */
    assert(server_ok("127.0.0.1:36100", "127.0.0.1", 36100));
    assert(server_ok("192.168.1.20:36101", "192.168.1.20", 36101));
    assert(server_ok("0.0.0.0:1", "0.0.0.0", 1));
    assert(server_ok("255.255.255.255:65535", "255.255.255.255", 65535));
    assert(server_ok("re-psn.example.org:36100", "re-psn.example.org", 36100));
    assert(server_ok("localhost:1", "localhost", 1));
    assert(server_ok("a1-b.c2:65535", "a1-b.c2", 65535));
    assert(server_ok("10.example:36100", "10.example", 36100));     /* a numeric label that is not the last */
    assert(server_ok("0x.example:36100", "0x.example", 36100));     /* 0x without digits is not a number */
    assert(server_ok("08.example:36100", "08.example", 36100));     /* 0 then a non-octal digit neither */
    assert(server_ok("0.example:36100", "0.example", 36100));
    /* typed by hand: any letter case, written out in lower case */
    assert(server_ok("Play.Example.ORG:36100", "play.example.org", 36100));
    assert(server_ok("LOCALHOST", "localhost", 36100));
    assert(server_ok("A1-B.C2:1", "a1-b.c2", 1));
    assert(bad_server("0X1F.example:36100"));    /* still a number in another base */
    assert(bad_server("0x1F.example:36100"));
    assert(bad_server("0O17.example:36100"));
    assert(bad_server("0B101.Example:36100"));
    assert(bad_server("Example.1:36100"));
    assert(bad_server("-A.example:36100"));
    assert(bad_server("A_B.example:36100"));
    /* host alone: the default port */
    assert(server_ok("127.0.0.1", "127.0.0.1", PSNR_DEFAULT_PORT));
    assert(server_ok("example.org", "example.org", 36100));

    /* ports */
    assert(bad_server("127.0.0.1:0"));
    assert(bad_server("127.0.0.1:65536"));
    assert(bad_server("127.0.0.1:99999"));
    assert(bad_server("127.0.0.1:"));
    assert(bad_server("127.0.0.1:036100"));
    assert(bad_server("127.0.0.1:+1"));
    assert(bad_server("127.0.0.1:-1"));
    assert(bad_server("127.0.0.1: 1"));
    assert(bad_server("127.0.0.1:1 "));
    assert(bad_server("127.0.0.1:1:2"));
    assert(bad_server("127.0.0.1:18446744073709551617"));
    /* IPv6, which the client cannot connect to */
    assert(bad_server("[::1]:1"));
    assert(bad_server("[::1]"));
    assert(bad_server("::1"));
    assert(bad_server("[2001:db8::1]:36100"));
    /* hosts */
    assert(bad_server(":36100"));
    assert(bad_server(" 127.0.0.1:36100"));
    assert(bad_server("127.0.0.1 :36100"));
    assert(bad_server("127.0.0.01:36100"));
    assert(bad_server("256.0.0.1:36100"));
    assert(bad_server("1.2.3:36100"));
    assert(bad_server("1.2.3.4.5:36100"));
    assert(bad_server("127.1:36100"));
    assert(bad_server("2130706433:36100"));
    assert(bad_server("0x7f000001:36100"));
    assert(bad_server("0x7f.example:36100"));
    assert(bad_server("0o17.example:36100"));
    assert(bad_server("0b101.example:36100"));
    assert(bad_server("010.example:36100"));
    assert(bad_server("example.org.:36100"));    /* the app writes host names without the trailing dot */
    assert(bad_server("example..org:36100"));
    assert(bad_server(".example.org:36100"));
    assert(bad_server("-a.example:36100"));
    assert(bad_server("a-.example:36100"));
    assert(bad_server("a_b.example:36100"));
    assert(bad_server("example.1:36100"));
    assert(bad_server("example.1a:36100"));      /* the last label starts with a letter */
    assert(bad_server("host/x:36100"));
    assert(bad_server("user@host:36100"));

    /* label and name lengths */
    memset(name, 'a', 63); name[63] = '\0';
    assert(server_ok(name, name, 36100));
    memset(name, 'a', 64); name[64] = '\0';
    assert(bad_server(name));
    for (i = 0; i < PSNR_HOST_MAX; i++) name[i] = (i % 2) ? '.' : 'a';   /* a.a.a...a: 253 bytes */
    name[PSNR_HOST_MAX] = '\0';
    snprintf(value, sizeof value, "%s:65535", name);
    assert(server_ok(value, name, 65535));
    assert(server(value, PSNR_HOST_MAX + 1, host, &port) == 1);
    assert(server(value, PSNR_HOST_MAX, NULL, NULL) == -1);         /* too long for the buffer */
    assert(server("localhost:1", 10, host, &port) == 1 && strcmp(host, "localhost") == 0);
    assert(server("localhost:1", 9, NULL, NULL) == -1);             /* the NUL does not fit */
    assert(server("localhost:1", 0, NULL, NULL) == -1);
    name[PSNR_HOST_MAX] = 'a'; name[PSNR_HOST_MAX + 1] = '\0';       /* 254 bytes */
    assert(bad_server(name));
    assert(server(name, PSNR_HOST_MAX + 8, NULL, NULL) == -1);      /* even with room for it */

    /* NULL outputs */
    assert(psnr_server_parse("localhost:1", NULL, 16, &port) == -1);
    assert(psnr_server_parse("localhost:1", host, sizeof host, NULL) == -1);
    assert(psnr_server_parse(NULL, NULL, 0, NULL) == 0);
}

static int title(const char* s)
{
    char t[PSNR_TITLE_ID_LEN + 1];
    int r;
    memset(t, '#', sizeof t);
    r = psnr_title_parse(s, t);
    if (r == 1) assert(strcmp(t, s) == 0);
    else { size_t i; for (i = 0; i < sizeof t; i++) assert(t[i] == '#'); }
    return r;
}

static void title_tests(void)
{
    assert(title(NULL) == 0);
    assert(title("") == 0);
    assert(title("NPWR00860_00") == 1);
    assert(title("AAAA00000_00") == 1);
    assert(title("ZZZZ99999_99") == 1);
    assert(title("npwr00860_00") == -1);    /* lower case */
    assert(title("NPWr00860_00") == -1);
    assert(title("NPWR0086_00") == -1);     /* too short */
    assert(title("NPWR00860_0") == -1);
    assert(title("NPWR00860_000") == -1);   /* too long */
    assert(title("NPWR008600_00") == -1);
    assert(title("NPWR00860-00") == -1);
    assert(title("NPWR00860 00") == -1);
    assert(title("NPW100860_00") == -1);
    assert(title("NPWR0086A_00") == -1);
    assert(title("NPWR00860_0A") == -1);
    assert(title(" NPWR00860_00") == -1);
    assert(title("NPWR00860_00 ") == -1);
    assert(title("RE-PSN-DEMO") == -1);     /* a comm_id the client takes, but not a title ID */
    assert(psnr_title_parse("NPWR00860_00", NULL) == -1);
}

static int room(const char* s, uint32_t want)
{
    uint32_t r = 7;
    int got = psnr_room_parse(s, &r);
    if (got == 1) assert(r == want);
    else assert(r == 7);
    return got;
}

static void room_tests(void)
{
    assert(room(NULL, 0) == 0);
    assert(room("", 0) == 0);
    assert(room("1", 1) == 1);
    assert(room("42", 42) == 1);
    assert(room("999999999", 999999999u) == 1);
    assert(room("4294967295", 4294967295u) == 1);
    assert(room("0", 0) == -1);
    assert(room("00", 0) == -1);
    assert(room("042", 0) == -1);
    assert(room("4294967296", 0) == -1);
    assert(room("9999999999", 0) == -1);
    assert(room("18446744073709551616", 0) == -1);
    assert(room("99999999999999999999999999", 0) == -1);
    assert(room("-1", 0) == -1);
    assert(room("+1", 0) == -1);
    assert(room(" 1", 0) == -1);
    assert(room("1 ", 0) == -1);
    assert(room("1\n", 0) == -1);
    assert(room("0x10", 0) == -1);
    assert(room("1e3", 0) == -1);
    assert(room("1.0", 0) == -1);
    assert(psnr_room_parse("1", NULL) == -1);
}

static void env_tests(void)
{
    char host[PSNR_HOST_MAX + 1], t[PSNR_TITLE_ID_LEN + 1];
    uint16_t port = 0;
    uint32_t r = 0;

    put_env("PSNR_SERVER", NULL);
    put_env("PSNR_TITLE", NULL);
    put_env("PSNR_ROOM", NULL);
    assert(psnr_env_server(host, sizeof host, &port) == 0);
    assert(psnr_env_title(t) == 0);
    assert(psnr_env_room(&r) == 0);

    put_env("PSNR_SERVER", "127.0.0.1:36101");
    put_env("PSNR_TITLE", "NPWR00860_00");
    put_env("PSNR_ROOM", "4294967295");
    assert(psnr_env_server(host, sizeof host, &port) == 1 && strcmp(host, "127.0.0.1") == 0 && port == 36101);
    assert(psnr_env_title(t) == 1 && strcmp(t, "NPWR00860_00") == 0);
    assert(psnr_env_room(&r) == 1 && r == 4294967295u);

    put_env("PSNR_SERVER", "[::1]:1");
    put_env("PSNR_TITLE", "NPWR00860");
    put_env("PSNR_ROOM", "0");
    port = 9; r = 9;
    assert(psnr_env_server(host, sizeof host, &port) == -1 && port == 9);
    assert(psnr_env_title(t) == -1);
    assert(psnr_env_room(&r) == -1 && r == 9);

#ifndef _WIN32   /* Windows has no empty variables: setting one to "" removes it */
    put_env("PSNR_SERVER", "");
    put_env("PSNR_TITLE", "");
    put_env("PSNR_ROOM", "");
    assert(psnr_env_server(host, sizeof host, &port) == 0);
    assert(psnr_env_title(t) == 0);
    assert(psnr_env_room(&r) == 0);
#endif
    put_env("PSNR_SERVER", NULL);
    put_env("PSNR_TITLE", NULL);
    put_env("PSNR_ROOM", NULL);
}

int main(void)
{
    server_tests();
    title_tests();
    room_tests();
    env_tests();
    printf("environment helpers passed\n");
    return 0;
}

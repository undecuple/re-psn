/* Linux fixture for the C client's clocks, round trip, per-thread connect error, NULL clients, decoder types and the HELLO
 * write budget. Link with -pthread -Wl,--wrap=send,--wrap=time,--wrap=clock_gettime: while armed, the wall clock (time)
 * and the monotonic clock (clock_gettime) are fake ones the test moves by hand, and a send of the HELLO header can be made
 * to cost fake time or be refused. A child process plays a server: it answers HELLO (ERROR 8 for a name starting
 * "taken"), GET_CAPS, and writes each HEARTBEAT's body to a pipe.
 *
 *   test_hardening heartbeat     the automatic heartbeat follows the monotonic clock: due 21 s after the last send though
 *                                the wall clock went back an hour, and not due 1 s later though it jumped two hours ahead
 *   test_hardening rtt           a reply to psnr_send, read by psnr_poll, is a round-trip sample; samples older than a
 *                                minute are not reported, and a reporting heartbeat then says 0xFFFF (unknown)
 *   test_hardening threads       psnr_connect_error is per thread: another thread's successful connect does not clear
 *                                this thread's ERROR 8, and a connect refused before connecting reports 0, not that 8
 *   test_hardening nulls         every function that takes a client returns its error value for NULL
 *   test_hardening types         the ROOM_JOINED, ROOM_LIST and RANKING decoders refuse another message type
 *   test_hardening hello-budget  psnr_connect_timeout's budget bounds the HELLO write too, not only the connect and reply
 */
#include <assert.h>
#include <pthread.h>
#include <signal.h>
#include <sys/wait.h>
#ifndef PSNR_SOURCE
#define PSNR_SOURCE "psnr.c"
#endif
#include PSNR_SOURCE

static int armed;
static uint64_t fake_ms;
static time_t fake_wall;
static int hello_cost;    /* fake ms a send of the HELLO header takes */
static int hello_stall;   /* refuse every send of the HELLO header (EAGAIN), 50 fake ms each */

ssize_t __real_send(int, const void*, size_t, int);
int __real_clock_gettime(clockid_t, struct timespec*);
time_t __real_time(time_t*);

int __wrap_clock_gettime(clockid_t id, struct timespec* ts)
{
    if (!armed || id != CLOCK_MONOTONIC) return __real_clock_gettime(id, ts);
    ts->tv_sec = (time_t)(fake_ms / 1000);
    ts->tv_nsec = (long)(fake_ms % 1000) * 1000000;
    return 0;
}

time_t __wrap_time(time_t* t)
{
    if (!armed) return __real_time(t);
    if (t) *t = fake_wall;
    return fake_wall;
}

ssize_t __wrap_send(int s, const void* p, size_t n, int flags)
{
    const uint8_t* b = (const uint8_t*)p;
    if (armed && n == 7 && b[0] == PSNR_HELLO) {
        if (hello_stall) { fake_ms += 50; errno = EAGAIN; return -1; }
        fake_ms += (uint64_t)hello_cost;
    }
    return __real_send(s, p, n, flags);
}

/* ---- the child's server ---- */

static int read_exact(int s, uint8_t* p, size_t n)
{
    while (n) {
        ssize_t k = recv(s, p, n, 0);
        if (k < 0 && errno == EINTR) continue;
        if (k <= 0) return 0;
        p += k;
        n -= (size_t)k;
    }
    return 1;
}

static void reply(int s, uint8_t type, const uint8_t* req, const uint8_t* body, uint16_t n)
{
    uint8_t f[64];
    f[0] = type;
    psnr_put16(f + 1, (uint16_t)(4 + n));
    memcpy(f + 3, req, 4);
    memcpy(f + 7, body, n);
    assert(send(s, f, 7u + n, 0) == (ssize_t)(7 + n));
}

static void serve(int listener, int report)
{
    static const uint8_t ack[13] = {0, 0, 0, 1, 127, 0, 0, 1, 0, 0, 0, 1, 0};
    static const uint8_t caps[6] = {0, 0, 0, 0, 0, 0};
    static const uint8_t taken[4] = {0, 0, 0, PSNR_E_NAME_TAKEN};
    for (;;) {
        int s = accept(listener, NULL, NULL);
        uint8_t h[3], b[1024];
        if (s < 0) { if (errno == EINTR) continue; _exit(1); }
        while (read_exact(s, h, 3)) {
            uint16_t n = psnr_get16(h + 1);
            if (n < 4 || !read_exact(s, b, n)) break;
            if (h[0] == PSNR_HELLO) {
                if (n >= 4 + 30 && memcmp(b + 4 + 12, "taken", 5) == 0) reply(s, PSNR_ERROR, b, taken, 4);
                else reply(s, PSNR_HELLO_ACK, b, ack, sizeof(ack));
            } else if (h[0] == PSNR_GET_CAPS) {
                reply(s, PSNR_CAPS, b, caps, sizeof(caps));
            } else if (h[0] == PSNR_HEARTBEAT) {
                int rec[2] = {n - 4, n >= 6 ? psnr_get16(b + 4) : -1};
                assert(write(report, rec, sizeof(rec)) == (ssize_t)sizeof(rec));
            }
        }
        close(s);
    }
}

static int listener_port(int* listener)
{
    struct sockaddr_in a = {0};
    socklen_t alen = sizeof(a);
    *listener = socket(AF_INET, SOCK_STREAM, 0);
    assert(*listener >= 0);
    a.sin_family = AF_INET;
    a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    assert(bind(*listener, (struct sockaddr*)&a, sizeof(a)) == 0);
    assert(listen(*listener, 4) == 0);
    assert(getsockname(*listener, (struct sockaddr*)&a, &alen) == 0);
    return ntohs(a.sin_port);
}

static pid_t start_server(int* port, int* report_rd)
{
    int listener, fds[2];
    pid_t child;
    *port = listener_port(&listener);
    assert(pipe(fds) == 0);
    child = fork();
    assert(child >= 0);
    if (child == 0) {
        close(fds[0]);
        armed = 0;
        alarm(12);   /* an alarm is not inherited: end even if the client side dies first */
        serve(listener, fds[1]);
        _exit(0);
    }
    close(fds[1]);
    close(listener);
    *report_rd = fds[0];
    return child;
}

static void stop_server(pid_t child)
{
    int status;
    kill(child, SIGTERM);
    assert(waitpid(child, &status, 0) == child);
}

/* 1 and the heartbeat's body length and rtt_ms (-1 without one) if the server got a HEARTBEAT within ms, else 0. */
static int heartbeat_seen(int fd, int ms, int* len, int* val)
{
    struct pollfd pf = {fd, POLLIN, 0};
    int rec[2];
    if (poll(&pf, 1, ms) <= 0) return 0;
    assert(read(fd, rec, sizeof(rec)) == (ssize_t)sizeof(rec));
    *len = rec[0];
    *val = rec[1];
    return 1;
}

/* Poll until the reply to req arrives (the fake clock does not move while waiting). */
static void poll_reply(psnr_client* c, uint32_t req, uint8_t type)
{
    psnr_msg m;
    for (;;) {
        int r = psnr_poll(c, &m);
        assert(r >= 0);
        if (r == 1) {
            int mine = m.req == req;
            assert(!mine || m.type == type);
            psnr_msg_free(&m);
            if (mine) return;
        } else {
            usleep(1000);
        }
    }
}

static void test_heartbeat(void)
{
    int port, rd, len, val;
    pid_t child = start_server(&port, &rd);
    psnr_msg m;
    psnr_client* c;
    armed = 1;
    fake_ms = 1000000;
    fake_wall = 2000000000;
    c = psnr_connect("127.0.0.1", (uint16_t)port, "HB-TEST", "hb", 0, NULL, NULL);
    assert(c);
    /* 21 s of monotonic time pass while the wall clock is set back an hour: the heartbeat is due. */
    fake_wall -= 3600;
    fake_ms += 21000;
    assert(psnr_poll(c, &m) == 0);
    assert(heartbeat_seen(rd, 2000, &len, &val));
    /* 1 s later the wall clock jumps two hours ahead: nothing is due. */
    fake_wall += 7200;
    fake_ms += 1000;
    assert(psnr_poll(c, &m) == 0);
    assert(!heartbeat_seen(rd, 300, &len, &val));
    /* 20 s after the heartbeat the next one is due. */
    fake_ms += 19000;
    assert(psnr_poll(c, &m) == 0);
    assert(heartbeat_seen(rd, 2000, &len, &val));
    psnr_close(c);
    armed = 0;
    stop_server(child);
}

static void test_rtt(void)
{
    int port, rd, len, val;
    pid_t child = start_server(&port, &rd);
    psnr_client* c;
    uint32_t req;
    armed = 1;
    fake_ms = 1000000;
    fake_wall = 2000000000;
    hello_cost = 400;
    c = psnr_connect("127.0.0.1", (uint16_t)port, "RTT-TEST", "rtt", 0, NULL, NULL);
    hello_cost = 0;
    assert(c);
    assert(psnr_rtt_ms(c) == 400);   /* the HELLO */
    /* A request sent with psnr_send and read back by psnr_poll 7 ms later is timed too. */
    req = psnr_send(c, PSNR_GET_CAPS, NULL, 0);
    assert(req);
    fake_ms += 7;
    poll_reply(c, req, PSNR_CAPS);
    assert(psnr_rtt_ms(c) == 7);
    /* A minute later both samples are too old to report. */
    fake_ms += 60001;
    assert(psnr_rtt_ms(c) == -1);
    psnr_report_rtt(c, 1);
    assert(psnr_heartbeat(c));
    assert(heartbeat_seen(rd, 2000, &len, &val) && len == 2 && val == 0xFFFF);
    /* A fresh reply is reported again. */
    req = psnr_send(c, PSNR_GET_CAPS, NULL, 0);
    assert(req);
    fake_ms += 9;
    poll_reply(c, req, PSNR_CAPS);
    assert(psnr_rtt_ms(c) == 9);
    assert(psnr_heartbeat(c));
    assert(heartbeat_seen(rd, 2000, &len, &val) && len == 2 && val == 9);
    /* Reporting off: an empty heartbeat, as before. */
    psnr_report_rtt(c, 0);
    assert(psnr_heartbeat(c));
    assert(heartbeat_seen(rd, 2000, &len, &val) && len == 0);
    psnr_close(c);
    armed = 0;
    stop_server(child);
}

static int thr_port;
static pthread_mutex_t thr_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t thr_cv = PTHREAD_COND_INITIALIZER;
static int thr_step;

static void thr_wait(int step)
{
    pthread_mutex_lock(&thr_mu);
    while (thr_step < step) pthread_cond_wait(&thr_cv, &thr_mu);
    pthread_mutex_unlock(&thr_mu);
}

static void thr_go(int step)
{
    pthread_mutex_lock(&thr_mu);
    thr_step = step;
    pthread_cond_broadcast(&thr_cv);
    pthread_mutex_unlock(&thr_mu);
}

static void* thread_a(void* arg)
{
    psnr_client* c = psnr_connect_timeout("127.0.0.1", (uint16_t)thr_port, "THR-TEST", "taken", 0, NULL, NULL, 3000);
    (void)arg;
    assert(!c && psnr_connect_error() == PSNR_E_NAME_TAKEN);
    thr_go(1);
    thr_wait(2);   /* thread b has connected */
    assert(psnr_connect_error() == PSNR_E_NAME_TAKEN);
    /* A name refused before connecting is this attempt's result: 0, not the 8 from before. */
    c = psnr_connect_timeout("127.0.0.1", (uint16_t)thr_port, "THIRTEEN-LONG", "a", 0, NULL, NULL, 3000);
    assert(!c && psnr_connect_error() == 0);
    return NULL;
}

static void* thread_b(void* arg)
{
    psnr_client* c;
    (void)arg;
    thr_wait(1);   /* thread a holds ERROR 8 */
    c = psnr_connect_timeout("127.0.0.1", (uint16_t)thr_port, "THR-TEST", "free", 0, NULL, NULL, 3000);
    assert(c && psnr_connect_error() == 0);
    psnr_close(c);
    thr_go(2);
    return NULL;
}

static void test_threads(void)
{
    int rd;
    pid_t child = start_server(&thr_port, &rd);
    pthread_t a, b;
    assert(pthread_create(&a, NULL, thread_a, NULL) == 0);
    assert(pthread_create(&b, NULL, thread_b, NULL) == 0);
    assert(pthread_join(a, NULL) == 0);
    assert(pthread_join(b, NULL) == 0);
    stop_server(child);
}

static void test_nulls(void)
{
    psnr_msg m;
    uint8_t ip[4] = {9, 9, 9, 9}, pkt[32], before[32];
    uint16_t port = 9;
    uint32_t from;
    const uint8_t* payload;
    size_t plen;
    assert(psnr_send(NULL, PSNR_GET_CAPS, NULL, 0) == 0);
    assert(psnr_heartbeat(NULL) == 0);
    assert(psnr_poll(NULL, &m) == -1);
    assert(psnr_call(NULL, PSNR_GET_CAPS, NULL, 0, &m, 10) == -1);
    assert(psnr_rtt_ms(NULL) == -1);
    psnr_report_rtt(NULL, 1);
    assert(psnr_dead_reason(NULL) == PSNR_DEAD_NONE);
    assert(psnr_last_os_error(NULL) == 0);
    psnr_server_addr(NULL, ip, &port);
    assert(ip[0] == 0 && ip[1] == 0 && ip[2] == 0 && ip[3] == 0 && port == 0);
    memset(pkt, 0x5a, sizeof(pkt));
    memcpy(before, pkt, sizeof(pkt));
    psnr_probe_packet(NULL, pkt);
    psnr_punch_packet(NULL, pkt);
    assert(memcmp(pkt, before, sizeof(pkt)) == 0);
    assert(psnr_pass_hint(NULL) == 0);
    assert(psnr_relay_available(NULL) == 0);
    assert(psnr_relay_wrap(NULL, 1, "x", 1, pkt, sizeof(pkt)) == 0);
    assert(psnr_relay_unwrap_from(NULL, ip, 1, pkt, sizeof(pkt), &from, &payload, &plen) == 0);
    assert(psnr_stream_connect(NULL, 1, 1, 10) == -1);
    assert(psnr_stream_accept(NULL, 1, 10) == -1);
    assert(psnr_auth(NULL, "p", 1, 10) == PSNR_AUTH_E_ARG);
    assert(psnr_set_compat_key(NULL, "k", 10) == PSNR_AUTH_E_ARG);
    psnr_close(NULL);
}

static void test_types(void)
{
    /* ROOM_JOINED: room 1, me 1, owner 1, max 4, flags 0, empty external and internal data, no members */
    uint8_t joined[22] = {0, 0, 0, 0, 0, 0, 0, 1, 0, 1, 0, 1, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0};
    uint8_t list[4] = {0, 0, 0, 0};          /* total 0, count 0 */
    uint8_t ranking[6] = {0, 0, 0, 0, 0, 0}; /* total 0, count 0 */
    psnr_msg m;
    psnr_room_joined rj;
    psnr_cursor cur;
    uint16_t total16;
    uint32_t total32;
    memset(&m, 0, sizeof(m));
    m.req = 1;
    m.data = joined; m.len = sizeof(joined);
    m.type = PSNR_ROOM_JOINED;
    assert(psnr_room_joined_parse(&m, &rj) == 1);
    m.type = PSNR_ROOM_LIST;
    assert(psnr_room_joined_parse(&m, &rj) == 0);
    m.data = list; m.len = sizeof(list);
    m.type = PSNR_ROOM_LIST;
    assert(psnr_room_list_parse(&m, &cur, &total16) == 1);
    m.type = PSNR_ERROR;
    assert(psnr_room_list_parse(&m, &cur, &total16) == 0);
    m.data = ranking; m.len = sizeof(ranking);
    m.type = PSNR_RANKING;
    assert(psnr_ranking_parse(&m, &cur, &total32) == 1);
    m.type = PSNR_ROOM_LIST;
    assert(psnr_ranking_parse(&m, &cur, &total32) == 0);
}

static void test_hello_budget(void)
{
    int listener, port = listener_port(&listener);   /* the kernel accepts into the backlog; nobody answers */
    uint64_t start;
    psnr_client* c;
    armed = 1;
    fake_ms = 1000000;
    hello_stall = 1;
    start = fake_ms;
    c = psnr_connect_timeout("127.0.0.1", (uint16_t)port, "BUDGET-T", "budget", 0, NULL, NULL, 1000);
    hello_stall = 0;
    armed = 0;
    assert(!c);
    /* The write gave up within the 1000 ms budget (one 50 ms refused send of slack), not after PSNR_SEND_TIMEOUT_MS. */
    printf("hello-budget: the write waited %llu fake ms\n", (unsigned long long)(fake_ms - start));
    assert(fake_ms - start <= 1000 + 50);
    close(listener);
}

int main(int argc, char** argv)
{
    assert(argc == 2);
    signal(SIGPIPE, SIG_IGN);
    alarm(10);
    if (strcmp(argv[1], "heartbeat") == 0) test_heartbeat();
    else if (strcmp(argv[1], "rtt") == 0) test_rtt();
    else if (strcmp(argv[1], "threads") == 0) test_threads();
    else if (strcmp(argv[1], "nulls") == 0) test_nulls();
    else if (strcmp(argv[1], "types") == 0) test_types();
    else if (strcmp(argv[1], "hello-budget") == 0) test_hello_budget();
    else assert(!"unknown mode");
    printf("%s: passed\n", argv[1]);
    return 0;
}

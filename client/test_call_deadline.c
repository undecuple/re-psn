/* Linux fixture for psnr_call's reply deadline. The header says the reply wait starts after the request has been sent, so
 * time spent inside the send (a socket that is slow to take the bytes) must not use up the reply budget. Link with
 * --wrap=send,--wrap=poll,--wrap=clock_gettime: while armed, the monotonic clock is a fake one, each send advances it by
 * 400 ms and each poll by the time it was asked to wait.
 *
 *   test_call_deadline late     the reply comes 150 ms of real time after the request; with a 200 ms budget it must be
 *                               returned (a deadline taken before the send would already have passed: 0)
 *   test_call_deadline silent   no reply: psnr_call returns 0 only after the full 200 ms budget has passed after the send
 */
#include <assert.h>
#include <signal.h>
#include <sys/wait.h>
#ifndef PSNR_SOURCE
#define PSNR_SOURCE "psnr.c"
#endif
#include PSNR_SOURCE

#define SEND_COST_MS 400
#define BUDGET_MS 200

static int armed;
static uint64_t fake_ms, fake_at_send_end;
static int silent;

ssize_t __real_send(int, const void*, size_t, int);
int __real_poll(struct pollfd*, nfds_t, int);
int __real_clock_gettime(clockid_t, struct timespec*);

int __wrap_clock_gettime(clockid_t id, struct timespec* ts)
{
    if (!armed || id != CLOCK_MONOTONIC) return __real_clock_gettime(id, ts);
    ts->tv_sec = (time_t)(fake_ms / 1000);
    ts->tv_nsec = (long)(fake_ms % 1000) * 1000000;
    return 0;
}

ssize_t __wrap_send(int s, const void* p, size_t n, int flags)
{
    ssize_t k = __real_send(s, p, n, flags);
    if (armed && k > 0) { fake_ms += SEND_COST_MS; fake_at_send_end = fake_ms; }
    return k;
}

int __wrap_poll(struct pollfd* pf, nfds_t n, int timeout)
{
    int r = __real_poll(pf, n, timeout);
    /* Silent mode: time passes while waiting, so the budget runs out. Late mode: it does not, so only the real arrival
     * of the reply ends the wait. */
    if (armed && silent && r == 0 && timeout > 0) fake_ms += (uint64_t)timeout;
    return r;
}

static void read_exact(int s, uint8_t* p, size_t n)
{
    while (n) {
        ssize_t k = recv(s, p, n, 0);
        if (k < 0 && errno == EINTR) continue;
        assert(k > 0);
        p += k;
        n -= (size_t)k;
    }
}

static void respond(int listener, int answer)
{
    uint8_t header[3], body[64];
    uint8_t ack[] = {PSNR_HELLO_ACK, 0, 12, 0, 0, 0, 1, 0, 0, 0, 1, 127, 0, 0, 1};
    uint8_t caps[] = {PSNR_CAPS, 0, 8, 0, 0, 0, 0, 0, 0, 0, 0x1f};
    int s = accept(listener, NULL, NULL);
    assert(s >= 0);
    read_exact(s, header, sizeof(header));
    assert(header[0] == PSNR_HELLO && psnr_get16(header + 1) <= sizeof(body));
    read_exact(s, body, psnr_get16(header + 1));
    assert(send(s, ack, sizeof(ack), 0) == (ssize_t)sizeof(ack));
    read_exact(s, header, sizeof(header));
    assert(header[0] == PSNR_GET_CAPS && psnr_get16(header + 1) == 4);
    read_exact(s, body, 4);
    memcpy(caps + 3, body, 4);   /* the reply carries the request id */
    if (answer) {
        usleep(150000);
        assert(send(s, caps, sizeof(caps), 0) == (ssize_t)sizeof(caps));
    }
    usleep(1500000);
    close(s);
}

int main(int argc, char** argv)
{
    struct sockaddr_in a = {0};
    socklen_t alen = sizeof(a);
    psnr_client* c;
    psnr_msg m;
    int listener, status, r;
    pid_t child;
    assert(argc == 2);
    silent = strcmp(argv[1], "silent") == 0;
    assert(silent || strcmp(argv[1], "late") == 0);
    alarm(8);
    listener = socket(AF_INET, SOCK_STREAM, 0);
    assert(listener >= 0);
    a.sin_family = AF_INET;
    a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    assert(bind(listener, (struct sockaddr*)&a, sizeof(a)) == 0);
    assert(listen(listener, 1) == 0);
    assert(getsockname(listener, (struct sockaddr*)&a, &alen) == 0);
    child = fork();
    assert(child >= 0);
    if (child == 0) {
        alarm(5);
        respond(listener, !silent);
        _exit(0);
    }
    c = psnr_connect_timeout("127.0.0.1", ntohs(a.sin_port), "DEADLINE-T", "deadline-test", 0, NULL, NULL, 2000);
    assert(c);
    armed = 1;
    fake_ms = 100000;
    r = psnr_call(c, PSNR_GET_CAPS, NULL, 0, &m, BUDGET_MS);
    armed = 0;
    assert(fake_at_send_end == 100000 + SEND_COST_MS);
    if (silent) {
        assert(r == 0);
        /* The whole budget ran after the send, not before it. */
        assert(fake_ms >= fake_at_send_end + BUDGET_MS);
    } else {
        assert(r == 1 && m.type == PSNR_CAPS && m.len == 4);
        psnr_msg_free(&m);
    }
    psnr_close(c);
    kill(child, SIGTERM);
    assert(waitpid(child, &status, 0) == child);
    close(listener);
    printf("%s: passed (clock after send %llu, at end %llu)\n", argv[1], (unsigned long long)fake_at_send_end,
           (unsigned long long)fake_ms);
    return 0;
}

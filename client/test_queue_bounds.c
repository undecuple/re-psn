/* Linux fixture for the receive-side bounds of psnr.c. A child process plays a server that answers HELLO and then floods
 * pushes (type 0xA3); the client side counts the bytes each recv takes.
 *
 *   test_queue_bounds pump     the server sends 16 MiB of small pushes without pause; one psnr_poll must read no more than
 *                              PSNR_PUMP_MAX_BYTES plus one recv's slack, and the rest must stay in the socket
 *   test_queue_bounds msgs     more than PSNR_MAX_QUEUED_MSGS empty pushes while psnr_call waits for a reply that never
 *                              comes: the call returns -1 with PSNR_DEAD_QUEUE_FULL, and the messages queued before that can
 *                              still be read, exactly PSNR_MAX_QUEUED_MSGS of them
 *   test_queue_bounds bytes    the same with 60000-byte pushes against PSNR_MAX_QUEUED_BYTES
 */
#include <assert.h>
#include <signal.h>
#include <sys/wait.h>
#ifndef PSNR_SOURCE
#define PSNR_SOURCE "psnr.c"
#endif
#include PSNR_SOURCE

static size_t recv_bytes;

ssize_t __real_recv(int, void*, size_t, int);

ssize_t __wrap_recv(int s, void* p, size_t n, int flags)
{
    ssize_t k = __real_recv(s, p, n, flags);
    if (k > 0) recv_bytes += (size_t)k;
    return k;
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

static void write_all(int s, const uint8_t* p, size_t n)
{
    while (n) {
        ssize_t k = send(s, p, n, MSG_NOSIGNAL);
        if (k < 0 && errno == EINTR) continue;
        if (k <= 0) _exit(0);   /* the client went away */
        p += k;
        n -= (size_t)k;
    }
}

/* The server child: answers HELLO, then sends `count` pushes of `body` bytes each, and holds the connection open. */
static void serve(int listener, size_t count, size_t body)
{
    uint8_t header[3], hello[64];
    uint8_t ack[] = {PSNR_HELLO_ACK, 0, 12, 0, 0, 0, 1, 0, 0, 0, 1, 127, 0, 0, 1};
    uint8_t* frame = (uint8_t*)calloc(1, 3 + body);
    size_t i;
    int s = accept(listener, NULL, NULL);
    assert(s >= 0 && frame);
    read_exact(s, header, sizeof(header));
    assert(header[0] == PSNR_HELLO && psnr_get16(header + 1) <= sizeof(hello));
    read_exact(s, hello, psnr_get16(header + 1));
    ack[3] = hello[0]; ack[4] = hello[1]; ack[5] = hello[2]; ack[6] = hello[3];   /* the reply carries the request id */
    write_all(s, ack, sizeof(ack));
    frame[0] = 0xA3;
    frame[1] = (uint8_t)(body >> 8);
    frame[2] = (uint8_t)body;
    for (i = 0; i < count; i++) write_all(s, frame, 3 + body);
    sleep(4);
    close(s);
}

int main(int argc, char** argv)
{
    struct sockaddr_in a = {0};
    socklen_t alen = sizeof(a);
    psnr_client* c;
    psnr_msg m;
    int listener, status, r, mode;   /* 0 pump, 1 msgs, 2 bytes */
    size_t count, body, n = 0;
    pid_t child;
    assert(argc == 2);
    mode = strcmp(argv[1], "pump") == 0 ? 0 : strcmp(argv[1], "msgs") == 0 ? 1 : 2;
    assert(mode != 2 || strcmp(argv[1], "bytes") == 0);
    if (mode == 0) { body = 20; count = (16u * 1024u * 1024u) / (3 + body); }
    else if (mode == 1) { body = 0; count = PSNR_MAX_QUEUED_MSGS + 200; }
    else { body = 60000; count = PSNR_MAX_QUEUED_BYTES / body + 20; }
    alarm(15);
    signal(SIGPIPE, SIG_IGN);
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
        alarm(12);
        serve(listener, count, body);
        _exit(0);
    }
    c = psnr_connect_timeout("127.0.0.1", ntohs(a.sin_port), "BOUNDS-T", "bounds-test", 0, NULL, NULL, 3000);
    assert(c);
    if (mode == 0) {
        size_t before, used;
        usleep(300000);   /* let the flood fill the socket */
        before = recv_bytes;
        r = psnr_poll(c, &m);
        used = recv_bytes - before;
        assert(r == 1 && m.type == 0xA3);
        psnr_msg_free(&m);
        /* one recv may take what is free in the buffer (up to the buffer's size) beyond the budget */
        assert(used <= PSNR_PUMP_MAX_BYTES + c->rx_cap);
        assert(used < 1024u * 1024u);
        printf("pump: one poll read %zu bytes (budget %u)\n", used, (unsigned)PSNR_PUMP_MAX_BYTES);
    } else {
        r = psnr_call(c, PSNR_GET_CAPS, NULL, 0, &m, 6000);
        assert(r == -1);
        assert(psnr_dead_reason(c) == PSNR_DEAD_QUEUE_FULL);
        while (psnr_poll(c, &m) == 1) { n++; psnr_msg_free(&m); }
        if (mode == 1) assert(n == PSNR_MAX_QUEUED_MSGS);
        else assert(n * body <= PSNR_MAX_QUEUED_BYTES && n * body + body > PSNR_MAX_QUEUED_BYTES);
        printf("%s: dead with QUEUE_FULL after %zu queued messages\n", argv[1], n);
    }
    psnr_close(c);
    kill(child, SIGTERM);
    assert(waitpid(child, &status, 0) == child);
    close(listener);
    printf("%s: passed\n", argv[1]);
    return 0;
}

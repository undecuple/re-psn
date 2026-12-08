/* adapter.c - a small runtime adapter around the C client, for docs/runtime-adapter.md.
 *
 * The "game" calls a lobby API that knows nothing of psnr. Each call goes into a request queue and returns a ticket. One
 * worker thread per connection owns the psnr_client: it sends with psnr_send, reads with psnr_poll, matches replies to
 * tickets and turns replies and pushes into events. The events go into a completion queue, and the game thread drains it
 * with rt_dispatch, so the game's callback only ever runs on the game thread.
 *
 * The main program is a self-test against a server on loopback. Five adapters start in one process. Three connect and
 * create, search, join, talk, record a score and lose a connection to a takeover; one is refused for a name that is too
 * long; one waits on a listener that never answers HELLO while the game queues a call and shuts it down, and the call
 * is answered with GAME_ERR_CANCELLED.
 *
 * Build: cc -std=gnu11 -Wall -Wextra -pedantic -pthread -Iclient client/psnr.c client/examples/guide/adapter.c -o adapter
 * Run:   PSNR_SERVER=127.0.0.1:36100 ./adapter
 * It reads what the desktop app's Play sets: PSNR_SERVER (required to go online), PSNR_TITLE (the title ID to connect
 * with, instead of COMM_ID) and PSNR_ROOM (a room to join once connected), with psnr_env_server, psnr_env_title and
 * psnr_env_room. */
#include "psnr.h"

#include <arpa/inet.h>
#include <inttypes.h>
#include <netinet/in.h>
#include <pthread.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <time.h>
#include <unistd.h>

#define COMM_ID     "RE-PSN-DEMO"   /* a made-up title, used when PSNR_TITLE is not set; a real adapter passes the title's own communication ID */
#define COMPAT_KEY  "demo-build-1"  /* build it from the build id and mod list (docs/integrating.md) */
#define BLOB_CAP    256             /* this example's own cap; the server takes up to 4096 bytes per blob */
#define REQ_MAX     64              /* queued guest calls per adapter */
#define PENDING_MAX 32              /* requests in flight per connection */
#define REPLY_MS    10000           /* the adapter's own deadline for a reply */

/* ---- the game's side: its own error codes, events and calls ---- */

enum {
    GAME_OK = 0,
    GAME_ERR_INVALID,      /* bad argument: the same call fails the same way */
    GAME_ERR_NOT_FOUND,    /* no such room, or it closed */
    GAME_ERR_FULL,         /* the room has no free place */
    GAME_ERR_PERMISSION,   /* only the owner may do that */
    GAME_ERR_STATE,        /* not in that room */
    GAME_ERR_LIMIT,        /* a server limit; for scores, possibly a store failure */
    GAME_ERR_SIGNIN,       /* the name is taken, a pass is refused, or the session is not set up */
    GAME_ERR_VERSION,      /* the room needs a different build or mods */
    GAME_ERR_UNAVAILABLE,  /* the relay is off */
    GAME_ERR_TIMEOUT,      /* no reply in time: the outcome is unknown */
    GAME_ERR_CONNECTION,   /* no connection, or it was lost before the reply: the outcome is unknown */
    GAME_ERR_CANCELLED,    /* the adapter shut down first */
    GAME_ERR_PROTOCOL,     /* a reply this adapter cannot read */
    GAME_ERR_BUSY          /* the request queue is full */
};

enum { OP_CREATE = 1, OP_SEARCH, OP_JOIN, OP_LEAVE, OP_SAY, OP_SCORE };

enum {
    EV_CONNECTED = 1,   /* value: the user id */
    EV_CONNECT_FAILED,  /* value: psnr_connect_error(), a hint only */
    EV_DISCONNECTED,    /* value: psnr_dead_reason() */
    EV_DONE,            /* a guest call finished: op, ticket, error and the fields below */
    EV_MEMBER_JOINED,   /* room, member */
    EV_MEMBER_LEFT,     /* room, member; value: the owner after the leave */
    EV_ROOM_MSG,        /* room, member (the sender), data */
    EV_ROOM_DATA,       /* room; value: which field */
    EV_KICKED           /* room */
};

typedef struct {
    int      type;          /* EV_* */
    int      op;            /* EV_DONE: OP_* */
    uint32_t ticket;        /* EV_DONE: what the guest call returned */
    int      error;         /* EV_DONE: GAME_OK or GAME_ERR_* */
    uint64_t room;          /* create, join: the room; search: the first room found */
    uint16_t member;        /* create, join: my member id; pushes: the member concerned */
    uint32_t value;         /* see the EV_* list; search: rooms in the reply; score: the rank */
    uint8_t* data;          /* a copy owned by the queue, valid during the callback only */
    uint16_t len;
} game_event;

/* ---- the adapter ---- */

typedef struct job {
    struct job* next;
    int      op;
    uint32_t ticket;
    uint64_t room;
    uint8_t  max;
    uint32_t board;
    int64_t  score;
    uint16_t len;
    uint8_t  data[BLOB_CAP];
} job;

typedef struct event {
    struct event* next;
    game_event e;
} event;

typedef struct runtime runtime;
typedef void (*event_fn)(runtime* rt, const game_event* e);

struct runtime {
    char      name[PSNR_ONLINE_ID_MAX + 8];
    char      host[PSNR_HOST_MAX + 1];
    uint16_t  port;
    pthread_t worker, game_thread;
    pthread_mutex_t lock;            /* guards everything below */
    job      *req_head, *req_tail;
    int       req_n;
    event    *ev_head, *ev_tail;
    int       stop;
    uint32_t  next_ticket;
    event_fn  on_event;
    void*     user;
};

typedef struct {
    uint32_t req;                    /* 0: free */
    uint32_t ticket;
    int      op;
    uint64_t deadline;
} pending;

/* psnr_connect_error and the connect policy are process-wide: connect one client at a time. */
static pthread_mutex_t connect_lock = PTHREAD_MUTEX_INITIALIZER;

/* The title ID every connection sends: PSNR_TITLE, or COMM_ID. Set once in main before any worker starts. */
static char comm_id[PSNR_COMM_ID_MAX + 1] = COMM_ID;

static uint64_t now_ms(void)
{
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000u + (uint64_t)ts.tv_nsec / 1000000u;
}

static void nap_ms(long ms)
{
    struct timespec ts = { ms / 1000, (ms % 1000) * 1000000L };
    nanosleep(&ts, NULL);
}

/* Worker side: queue an event for the game thread. The data is copied. */
static void post(runtime* rt, const game_event* e, const uint8_t* data, uint16_t len)
{
    event* ev = (event*)calloc(1, sizeof *ev);
    if (!ev) return;                 /* out of memory: a real adapter would mark the session broken */
    ev->e = *e;
    ev->e.data = NULL;
    ev->e.len = 0;
    if (len) {
        ev->e.data = (uint8_t*)malloc(len);
        if (ev->e.data) { memcpy(ev->e.data, data, len); ev->e.len = len; }
    }
    pthread_mutex_lock(&rt->lock);
    if (rt->ev_tail) rt->ev_tail->next = ev; else rt->ev_head = ev;
    rt->ev_tail = ev;
    pthread_mutex_unlock(&rt->lock);
}

static void post_done(runtime* rt, int op, uint32_t ticket, int error)
{
    game_event e;
    memset(&e, 0, sizeof e);
    e.type = EV_DONE; e.op = op; e.ticket = ticket; e.error = error;
    post(rt, &e, NULL, 0);
}

static job* pop_job(runtime* rt)
{
    job* j;
    pthread_mutex_lock(&rt->lock);
    j = rt->req_head;
    if (j) {
        rt->req_head = j->next;
        if (!rt->req_head) rt->req_tail = NULL;
        rt->req_n--;
    }
    pthread_mutex_unlock(&rt->lock);
    return j;
}

/* A server ERROR code, in the game's terms. */
static int game_error(uint32_t code)
{
    switch (code) {
    case PSNR_E_BAD_REQUEST:  return GAME_ERR_INVALID;
    case PSNR_E_NOT_FOUND:    return GAME_ERR_NOT_FOUND;
    case PSNR_E_ROOM_FULL:    return GAME_ERR_FULL;
    case PSNR_E_NOT_OWNER:    return GAME_ERR_PERMISSION;
    case PSNR_E_NOT_IN_ROOM:  return GAME_ERR_STATE;
    case PSNR_E_LIMIT:        return GAME_ERR_LIMIT;
    case PSNR_E_NO_HELLO:
    case PSNR_E_NAME_TAKEN:
    case PSNR_E_PASS:         return GAME_ERR_SIGNIN;
    case PSNR_E_NO_RELAY:     return GAME_ERR_UNAVAILABLE;
    case PSNR_E_INCOMPATIBLE: return GAME_ERR_VERSION;
    default:                  return GAME_ERR_PROTOCOL;   /* a code from a newer server */
    }
}

/* Connect, then the blocking setup calls. All of this runs on the worker, never on the game thread. */
static psnr_client* connect_and_setup(runtime* rt)
{
    uint32_t user = 0;
    uint8_t ip[4] = {0};
    game_event e;
    psnr_client* c;
    psnr_msg m;
    uint32_t caps = 0;

    memset(&e, 0, sizeof e);
    pthread_mutex_lock(&connect_lock);
    c = psnr_connect_timeout(rt->host, rt->port, comm_id, rt->name, 0, &user, ip, 3000);
    e.value = c ? user : (uint32_t)psnr_connect_error();
    pthread_mutex_unlock(&connect_lock);
    if (!c) {
        e.type = EV_CONNECT_FAILED;
        post(rt, &e, NULL, 0);
        return NULL;
    }
    psnr_report_rtt(c, 1);
    /* What the server offers, then the compatibility key, before the first room request. */
    if (psnr_call(c, PSNR_GET_CAPS, NULL, 0, &m, 2000) == 1) {
        psnr_caps k;
        if (psnr_caps_parse(&m, &k)) caps = k.bits;     /* an ERROR from an old server: nothing reported */
        psnr_msg_free(&m);
    }
    if ((caps & PSNR_CAP_COMPAT_KEY) && psnr_set_compat_key(c, COMPAT_KEY, 2000) != 0)
        fprintf(stderr, "%s: the server refused the compatibility key; rooms are not filtered\n", rt->name);
    e.type = EV_CONNECTED;
    post(rt, &e, NULL, 0);
    return c;
}

/* Build and send one guest call. Returns the request id, or 0 (the job is then finished with an error). */
static uint32_t send_job(runtime* rt, psnr_client* c, const job* j)
{
    uint8_t body[32 + 2 * (2 + BLOB_CAP)];
    uint8_t* p = body;
    uint8_t type;
    uint32_t req;
    switch (j->op) {
    case OP_CREATE:   /* max u8, flags u32, external, internal and member data blobs */
        *p++ = j->max;
        p = psnr_put32(p, 0);
        p = psnr_put16(p, j->len); memcpy(p, j->data, j->len); p += j->len;
        p = psnr_put16(p, 0);
        p = psnr_put16(p, 0);
        type = PSNR_CREATE_ROOM;
        break;
    case OP_SEARCH:   /* start u16, max u16: the first page only, to keep this short */
        p = psnr_put16(psnr_put16(p, 0), 10);
        type = PSNR_SEARCH_ROOMS;
        break;
    case OP_JOIN:     /* room u64, member data blob */
        p = psnr_put16(psnr_put64(p, j->room), 0);
        type = PSNR_JOIN_ROOM;
        break;
    case OP_LEAVE:
        p = psnr_put64(p, j->room);
        type = PSNR_LEAVE_ROOM;
        break;
    case OP_SAY:      /* room u64, to u16 (0: everyone else), data blob */
        p = psnr_put16(psnr_put16(psnr_put64(p, j->room), 0), j->len);
        memcpy(p, j->data, j->len); p += j->len;
        type = PSNR_ROOM_MESSAGE;
        break;
    case OP_SCORE:    /* board u32, order u8 (0: higher is better), score s64, comment blob */
        p = psnr_put32(p, j->board);
        *p++ = 0;
        p = psnr_put16(psnr_put64(p, (uint64_t)j->score), 0);
        type = PSNR_RECORD_SCORE;
        break;
    default:
        post_done(rt, j->op, j->ticket, GAME_ERR_INVALID);
        return 0;
    }
    req = psnr_send(c, type, body, (uint32_t)(p - body));
    if (!req)   /* a dead connection (the next psnr_poll returns -1), or a bad length */
        post_done(rt, j->op, j->ticket, psnr_dead_reason(c) == PSNR_DEAD_NONE ? GAME_ERR_INVALID : GAME_ERR_CONNECTION);
    return req;
}

/* A reply to one of our requests. The message is freed by the caller. */
static void on_reply(runtime* rt, pending* pd, const psnr_msg* m)
{
    game_event e;
    memset(&e, 0, sizeof e);
    e.type = EV_DONE; e.op = pd->op; e.ticket = pd->ticket;
    if (m->type == PSNR_ERROR) {
        e.error = m->len >= 4 ? game_error(psnr_get32(m->data)) : GAME_ERR_PROTOCOL;
    } else if (pd->op == OP_CREATE || pd->op == OP_JOIN) {
        psnr_room_joined rj;
        if (m->type == PSNR_ROOM_JOINED && psnr_room_joined_parse(m, &rj)) {
            e.room = rj.room_id; e.member = rj.my_member; e.value = rj.members.count;
        } else e.error = GAME_ERR_PROTOCOL;
    } else if (pd->op == OP_SEARCH) {
        psnr_cursor cur;
        psnr_room r;
        if (m->type == PSNR_ROOM_LIST && psnr_room_list_parse(m, &cur, NULL)) {
            while (psnr_room_next(&cur, &r)) if (e.value++ == 0) e.room = r.room_id;
        } else e.error = GAME_ERR_PROTOCOL;
    } else if (pd->op == OP_SCORE) {
        if (m->type == PSNR_SCORE_RECORDED && m->len == 4) e.value = psnr_get32(m->data);
        else e.error = GAME_ERR_PROTOCOL;
    } else if (m->type != PSNR_OK) {
        e.error = GAME_ERR_PROTOCOL;
    }
    pd->req = 0;
    post(rt, &e, NULL, 0);
}

/* A push (req 0). Checks every length before it reads a field. */
static void on_push(runtime* rt, const psnr_msg* m)
{
    game_event e;
    psnr_member mb;
    memset(&e, 0, sizeof e);
    if (m->len < 8) return;
    e.room = psnr_get64(m->data);
    switch (m->type) {
    case PSNR_MEMBER_JOINED:
        if (!psnr_member_parse(m->data + 8, m->len - 8, &mb, NULL)) return;
        e.type = EV_MEMBER_JOINED; e.member = mb.member_id;
        break;
    case PSNR_MEMBER_LEFT:
        if (m->len != 12) return;
        e.type = EV_MEMBER_LEFT; e.member = psnr_get16(m->data + 8); e.value = psnr_get16(m->data + 10);
        break;
    case PSNR_ROOM_MSG: {
        uint16_t n;
        if (m->len < 14) return;
        n = psnr_get16(m->data + 12);
        if ((uint32_t)14 + n > m->len) return;
        e.type = EV_ROOM_MSG; e.member = psnr_get16(m->data + 8);
        post(rt, &e, m->data + 14, n > BLOB_CAP ? BLOB_CAP : n);
        return; }
    case PSNR_ROOM_DATA:
        if (m->len < 11) return;
        e.type = EV_ROOM_DATA; e.value = m->data[8];
        break;
    case PSNR_KICKED:
        e.type = EV_KICKED;
        break;
    default:
        return;   /* ROUTE, STREAM_OFFER, PEER_KEY, NOTICE: peer transport and notices would go here */
    }
    post(rt, &e, NULL, 0);
}

static void* worker_main(void* arg)
{
    runtime* rt = (runtime*)arg;
    pending pend[PENDING_MAX];
    psnr_client* c = connect_and_setup(rt);
    job* j;
    int i;

    memset(pend, 0, sizeof pend);
    for (;;) {
        int busy = 0, stop, slot;
        pthread_mutex_lock(&rt->lock);
        stop = rt->stop;
        pthread_mutex_unlock(&rt->lock);
        if (stop) break;

        /* 1. Send what the game asked for, while there is a free pending slot. */
        for (;;) {
            for (slot = 0; slot < PENDING_MAX && pend[slot].req; slot++) {}
            if (slot == PENDING_MAX || !(j = pop_job(rt))) break;
            busy = 1;
            if (!c) post_done(rt, j->op, j->ticket, GAME_ERR_CONNECTION);
            else if ((pend[slot].req = send_job(rt, c, j)) != 0) {
                pend[slot].ticket = j->ticket;
                pend[slot].op = j->op;
                pend[slot].deadline = now_ms() + REPLY_MS;
            }
            free(j);
        }

        /* 2. Read every reply and push that is ready. psnr_poll also sends the heartbeat when one is due. */
        while (c) {
            psnr_msg m;
            int r = psnr_poll(c, &m);
            if (r == 0) break;
            if (r < 0) {   /* lost, and the queue is drained: fail what is pending, tell the game, do not reconnect */
                game_event e;
                memset(&e, 0, sizeof e);
                e.type = EV_DISCONNECTED;
                e.value = (uint32_t)psnr_dead_reason(c);   /* read it before psnr_close */
                for (i = 0; i < PENDING_MAX; i++)
                    if (pend[i].req) { post_done(rt, pend[i].op, pend[i].ticket, GAME_ERR_CONNECTION); pend[i].req = 0; }
                post(rt, &e, NULL, 0);
                psnr_close(c);
                c = NULL;
                break;
            }
            busy = 1;
            if (m.req == 0) on_push(rt, &m);
            else {
                for (i = 0; i < PENDING_MAX && pend[i].req != m.req; i++) {}
                if (i < PENDING_MAX) on_reply(rt, &pend[i], &m);
                /* else: a late reply to a request that already timed out, or to a setup call; drop it */
            }
            psnr_msg_free(&m);   /* every message, replies, pushes and errors alike */
        }

        /* 3. The adapter's own deadline. The request is not cancelled: the server may still apply it. */
        for (i = 0; i < PENDING_MAX; i++)
            if (pend[i].req && now_ms() >= pend[i].deadline) {
                post_done(rt, pend[i].op, pend[i].ticket, GAME_ERR_TIMEOUT);
                pend[i].req = 0;
            }

        if (!busy) nap_ms(5);
    }

    /* Shutdown: whatever is in flight or still queued gets an answer, then the connection closes. */
    for (i = 0; i < PENDING_MAX; i++)
        if (pend[i].req) post_done(rt, pend[i].op, pend[i].ticket, GAME_ERR_CANCELLED);
    while ((j = pop_job(rt))) { post_done(rt, j->op, j->ticket, GAME_ERR_CANCELLED); free(j); }
    if (c) psnr_close(c);
    return NULL;
}

/* ---- the calls the game makes (on the game thread) ---- */

/* Queue a guest call. Returns its ticket, or 0 when the queue is full or an argument is bad. */
static uint32_t rt_call(runtime* rt, int op, uint64_t room, const void* data, size_t len, uint32_t board, int64_t score)
{
    job* j;
    uint32_t t;
    if (len > BLOB_CAP) return 0;
    j = (job*)calloc(1, sizeof *j);
    if (!j) return 0;
    j->op = op; j->room = room; j->max = 4; j->board = board; j->score = score; j->len = (uint16_t)len;
    if (len) memcpy(j->data, data, len);
    pthread_mutex_lock(&rt->lock);
    if (rt->req_n >= REQ_MAX || rt->stop) { pthread_mutex_unlock(&rt->lock); free(j); return 0; }
    if (++rt->next_ticket == 0) rt->next_ticket = 1;
    t = j->ticket = rt->next_ticket;
    if (rt->req_tail) rt->req_tail->next = j; else rt->req_head = j;
    rt->req_tail = j;
    rt->req_n++;
    pthread_mutex_unlock(&rt->lock);
    return t;
}

/* Deliver the queued events. Call it from the game thread, for example once per frame. */
static int rt_dispatch(runtime* rt)
{
    int n = 0;
    for (;;) {
        event* ev;
        pthread_mutex_lock(&rt->lock);
        ev = rt->ev_head;
        if (ev) { rt->ev_head = ev->next; if (!rt->ev_head) rt->ev_tail = NULL; }
        pthread_mutex_unlock(&rt->lock);
        if (!ev) return n;
        rt->on_event(rt, &ev->e);
        free(ev->e.data);
        free(ev);
        n++;
    }
}

static int rt_start(runtime* rt, const char* host, uint16_t port, const char* name, event_fn fn, void* user)
{
    memset(rt, 0, sizeof *rt);
    snprintf(rt->host, sizeof rt->host, "%s", host);
    snprintf(rt->name, sizeof rt->name, "%s", name);
    rt->port = port;
    rt->on_event = fn;
    rt->user = user;
    rt->game_thread = pthread_self();
    pthread_mutex_init(&rt->lock, NULL);
    return pthread_create(&rt->worker, NULL, worker_main, rt) == 0;
}

/* Stop the worker, then deliver what it answered on the way out (cancellations) on the game thread. */
static void rt_stop(runtime* rt)
{
    pthread_mutex_lock(&rt->lock);
    rt->stop = 1;
    pthread_mutex_unlock(&rt->lock);
    pthread_join(rt->worker, NULL);
    rt_dispatch(rt);
    pthread_mutex_destroy(&rt->lock);
}

/* ---- the self-test: a pretend game ---- */

typedef struct {
    int connected, failed, disconnected, joined, left, msgs, done, wrong_thread;
    uint32_t value;
    game_event last;   /* the last EV_DONE, without data */
    char msg[BLOB_CAP + 1];
} seen;

static void on_event(runtime* rt, const game_event* e)
{
    seen* s = (seen*)rt->user;
    if (!pthread_equal(pthread_self(), rt->game_thread)) s->wrong_thread++;
    switch (e->type) {
    case EV_CONNECTED:      s->connected++; break;
    case EV_CONNECT_FAILED: s->failed++; s->value = e->value; break;
    case EV_DISCONNECTED:   s->disconnected++; s->value = e->value; break;
    case EV_MEMBER_JOINED:  s->joined++; break;
    case EV_MEMBER_LEFT:    s->left++; break;
    case EV_ROOM_MSG:       /* copy: e->data is freed when the callback returns */
        memcpy(s->msg, e->data, e->len); s->msg[e->len] = '\0'; s->msgs++; break;
    case EV_DONE:           s->last = *e; s->last.data = NULL; s->done++; break;
    default: break;
    }
}

static runtime* all[4];
static int nall;

/* The game loop: deliver every adapter's events until check(arg) holds, for up to 5 seconds. */
static int pump_until(int (*check)(void*), void* arg)
{
    uint64_t end = now_ms() + 5000;
    while (now_ms() < end) {
        int i;
        for (i = 0; i < nall; i++) rt_dispatch(all[i]);
        if (check(arg)) return 1;
        nap_ms(5);   /* a frame */
    }
    return 0;
}

static int flag_set(void* arg) { return *(int*)arg > 0; }

typedef struct { seen* s; uint32_t ticket; } waiting;
static int ticket_done(void* arg) { waiting* w = (waiting*)arg; return w->s->done && w->s->last.ticket == w->ticket; }

/* Make one guest call and run the game loop until it finishes. Returns the game error, or -1 if it never did. */
static int call_and_wait(runtime* rt, int op, uint64_t room, const char* text, int64_t score, game_event* out)
{
    waiting w;
    w.s = (seen*)rt->user;
    w.ticket = rt_call(rt, op, room, text, text ? strlen(text) : 0, 1, score);
    if (!w.ticket) return GAME_ERR_BUSY;
    if (!pump_until(ticket_done, &w)) return -1;
    *out = w.s->last;
    return out->error;
}

#define CHECK(c, what) do { if (!(c)) { fprintf(stderr, "FAIL: %s\n", what); return 1; } } while (0)

int main(void)
{
    char host[PSNR_HOST_MAX + 1];
    char title[PSNR_TITLE_ID_LEN + 1];
    uint16_t port = 0;
    uint32_t env_room = 0;
    runtime a, b, b2, bad, slow;
    seen sa, sb, sb2, sbad, sslow;
    struct sockaddr_in la;
    socklen_t lalen = sizeof la;
    int silent;
    uint32_t t;
    game_event e;
    uint64_t room;
    int r;

    signal(SIGPIPE, SIG_IGN);   /* psnr.h: a write to a closed connection can raise SIGPIPE */
    /* What the desktop app's Play sets. Each helper writes its output only when the value is set and valid. */
    r = psnr_env_server(host, sizeof host, &port);
    if (r == 0) { printf("PSNR_SERVER is not set: staying offline\n"); return 0; }
    CHECK(r == 1, "PSNR_SERVER is not host[:port]");
    r = psnr_env_title(title);
    if (r == 1) snprintf(comm_id, sizeof comm_id, "%s", title);
    else if (r < 0) printf("PSNR_TITLE is not a title ID: using %s\n", comm_id);

    memset(&sa, 0, sizeof sa); memset(&sb, 0, sizeof sb); memset(&sb2, 0, sizeof sb2); memset(&sbad, 0, sizeof sbad);
    memset(&sslow, 0, sizeof sslow);
    CHECK(rt_start(&a, host, port, "adapter_a", on_event, &sa), "start a");
    CHECK(rt_start(&b, host, port, "adapter_b", on_event, &sb), "start b");
    all[nall++] = &a; all[nall++] = &b;
    CHECK(pump_until(flag_set, &sa.connected) && pump_until(flag_set, &sb.connected), "connect");
    printf("connected\n");

    /* PSNR_ROOM: join that room once connected. A room that closed since the link was made, or a value that is not a
     * room number, leaves the player in the lobby without an error. */
    r = psnr_env_room(&env_room);
    if (r < 0) printf("PSNR_ROOM is not a room number: staying in the lobby\n");
    if (r == 1) {
        r = call_and_wait(&a, OP_JOIN, env_room, NULL, 0, &e);
        if (r != GAME_OK) printf("PSNR_ROOM %" PRIu32 ": game error %d, staying in the lobby\n", env_room, r);
        else {
            printf("joined room %" PRIu32 " from PSNR_ROOM as member %u\n", env_room, e.member);
            /* A game stays. This self-test leaves again, so the checks below see only the room they make. */
            CHECK(call_and_wait(&a, OP_LEAVE, env_room, NULL, 0, &e) == GAME_OK, "leave the PSNR_ROOM room");
        }
    }

    CHECK(call_and_wait(&a, OP_CREATE, 0, "mode=1", 0, &e) == GAME_OK && e.member == 1, "create");
    room = e.room;
    printf("created room %" PRIu64 "\n", room);

    CHECK(call_and_wait(&b, OP_SEARCH, 0, NULL, 0, &e) == GAME_OK && e.value >= 1 && e.room == room, "search");
    CHECK(call_and_wait(&b, OP_JOIN, room, NULL, 0, &e) == GAME_OK && e.member == 2 && e.value == 2, "join");
    CHECK(pump_until(flag_set, &sa.joined), "member joined push");
    printf("joined as member %u\n", e.member);

    CHECK(call_and_wait(&b, OP_SAY, room, "hello", 0, &e) == GAME_OK, "say");
    CHECK(pump_until(flag_set, &sa.msgs) && !strcmp(sa.msg, "hello"), "room message push");
    printf("message: %s\n", sa.msg);

    CHECK(call_and_wait(&a, OP_SCORE, 0, NULL, 1234, &e) == GAME_OK && e.value == 1, "score");
    printf("score rank %u\n", e.value);

    r = call_and_wait(&b, OP_JOIN, 999999999u, NULL, 0, &e);
    CHECK(r == GAME_ERR_NOT_FOUND, "join of a missing room");
    printf("missing room: game error %d\n", r);

    /* The same name from the same address takes the connection over: b's worker sees it close. */
    CHECK(rt_start(&b2, host, port, "adapter_b", on_event, &sb2), "start b2");
    all[nall++] = &b2;
    CHECK(pump_until(flag_set, &sb2.connected), "connect b2");
    CHECK(pump_until(flag_set, &sb.disconnected) && sb.value == PSNR_DEAD_PEER_CLOSED, "disconnect seen");
    CHECK(pump_until(flag_set, &sa.left), "member left push");
    CHECK(call_and_wait(&b, OP_SAY, room, "late", 0, &e) == GAME_ERR_CONNECTION, "call after disconnect");
    printf("disconnected (reason %u)\n", sb.value);

    /* A name over 16 bytes is refused before anything is sent: the failure still arrives as an event. */
    CHECK(rt_start(&bad, host, port, "a_name_that_is_too_long", on_event, &sbad), "start bad");
    all[nall++] = &bad;
    CHECK(pump_until(flag_set, &sbad.failed), "connect failure event");
    printf("connect failed as expected\n");

    CHECK(call_and_wait(&a, OP_LEAVE, room, NULL, 0, &e) == GAME_OK, "leave");

    /* Shutdown with a call still queued. A listener that never accepts holds the worker in its connect (the 3 s HELLO
     * wait), so the call is still in the queue when the game stops the adapter, and it must be answered all the same. */
    silent = socket(AF_INET, SOCK_STREAM, 0);
    memset(&la, 0, sizeof la);
    la.sin_family = AF_INET;
    la.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    CHECK(silent >= 0 && bind(silent, (struct sockaddr*)&la, sizeof la) == 0 && listen(silent, 4) == 0 &&
          getsockname(silent, (struct sockaddr*)&la, &lalen) == 0, "silent listener");
    CHECK(rt_start(&slow, "127.0.0.1", ntohs(la.sin_port), "adapter_slow", on_event, &sslow), "start slow");
    t = rt_call(&slow, OP_SCORE, 0, NULL, 0, 1, 1);
    CHECK(t != 0, "queue a call");
    rt_stop(&slow);   /* does not wait for the call: it stops the worker, then delivers what it answered */
    CHECK(sslow.failed == 1 && sslow.done == 1 && sslow.last.ticket == t && sslow.last.error == GAME_ERR_CANCELLED,
          "queued call answered at shutdown");
    close(silent);
    printf("queued call at shutdown: game error %d\n", sslow.last.error);

    rt_stop(&a); rt_stop(&b); rt_stop(&b2); rt_stop(&bad);
    CHECK(!sa.wrong_thread && !sb.wrong_thread && !sb2.wrong_thread && !sbad.wrong_thread && !sslow.wrong_thread, "callbacks on the game thread");
    printf("adapter ok\n");
    return 0;
}

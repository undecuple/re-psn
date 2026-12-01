/* psnr_util.h, part 1: blobs and one checked call */
#ifndef PSNR_UTIL_H
#define PSNR_UTIL_H
#include "psnr.h"
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

typedef struct { const void* p; uint16_t n; } blob_t;
#define STR(s)   ((blob_t){ (s), (uint16_t)strlen(s) })
#define NOBLOB   ((blob_t){ NULL, 0 })
#define BLOB_MAX 4096                    /* the server's limit for every blob in a room request */

static inline uint8_t* put_blob(uint8_t* p, blob_t b)
{
    p = psnr_put16(p, b.n);
    if (b.n) memcpy(p, b.p, b.n);
    return p + b.n;
}

/* Results of call_ok. Anything but CALL_OK leaves nothing for you to free. */
enum {
    CALL_OK      = 1,    /* the reply has type `want`; you own it, free it with psnr_msg_free */
    CALL_REFUSED = 0,    /* the server answered ERROR; its code is in *err */
    CALL_TIMEOUT = -1,   /* no reply in time. The request may still take effect on the server. */
    CALL_DEAD    = -2,   /* the connection is lost or the send failed */
    CALL_ODD     = -3    /* a reply of a type you did not expect, or a bad request built locally */
};

static inline int call_ok(psnr_client* c, uint8_t type, const void* body, uint32_t len,
                          uint8_t want, psnr_msg* r, uint32_t* err)
{
    int rc = psnr_call(c, type, body, len, r, 3000);
    *err = 0;
    if (rc == 0) return CALL_TIMEOUT;
    if (rc < 0) return CALL_DEAD;
    if (r->type == PSNR_ERROR) {           /* an ERROR is a normal reply: psnr_call returned 1 */
        *err = r->len >= 4 ? psnr_get32(r->data) : 0;
        psnr_msg_free(r);
        return CALL_REFUSED;
    }
    if (r->type != want) { psnr_msg_free(r); return CALL_ODD; }
    return CALL_OK;
}

/* The same for requests answered by a bare OK: the reply is freed for you. */
static inline int call_done(psnr_client* c, uint8_t type, const void* body, uint32_t len, uint32_t* err)
{
    psnr_msg r;
    int rc = call_ok(c, type, body, len, PSNR_OK, &r, err);
    if (rc == CALL_OK) psnr_msg_free(&r);
    return rc;
}

static inline void nap_ms(long ms)
{
    struct timespec ts = { ms / 1000, (ms % 1000) * 1000000L };
    nanosleep(&ts, NULL);
}

/* the header continues in the next parts; the last line of the file is: #endif */

/* psnr_util.h, part 2: create, join, leave */
static inline int room_create(psnr_client* c, uint8_t max, uint32_t flags,
                              blob_t ext, blob_t intl, blob_t mem, psnr_msg* r, uint32_t* err)
{
    static uint8_t body[5 + 3 * (2 + BLOB_MAX)];
    uint8_t* p = body;
    if (max == 0 || ext.n > BLOB_MAX || intl.n > BLOB_MAX || mem.n > BLOB_MAX) { *err = PSNR_E_BAD_REQUEST; return CALL_ODD; }
    *p++ = max;                               /* a bare u8 */
    p = psnr_put32(p, flags);
    p = put_blob(p, ext);
    p = put_blob(p, intl);
    p = put_blob(p, mem);
    return call_ok(c, PSNR_CREATE_ROOM, body, (uint32_t)(p - body), PSNR_ROOM_JOINED, r, err);
}

static inline int room_join(psnr_client* c, uint64_t room, blob_t mem, psnr_msg* r, uint32_t* err)
{
    static uint8_t body[8 + 2 + BLOB_MAX];
    uint8_t* p = psnr_put64(body, room);
    if (mem.n > BLOB_MAX) { *err = PSNR_E_BAD_REQUEST; return CALL_ODD; }
    p = put_blob(p, mem);
    return call_ok(c, PSNR_JOIN_ROOM, body, (uint32_t)(p - body), PSNR_ROOM_JOINED, r, err);
}

static inline int room_leave(psnr_client* c, uint64_t room, uint32_t* err)
{
    uint8_t body[8];
    psnr_put64(body, room);
    return call_done(c, PSNR_LEAVE_ROOM, body, sizeof body, err);
}

/* psnr_util.h, part 3: show a ROOM_JOINED reply */
static inline int show_room(const psnr_msg* r)
{
    psnr_room_joined rj;
    psnr_member m;
    psnr_cursor cur;
    if (r->type != PSNR_ROOM_JOINED || !psnr_room_joined_parse(r, &rj)) return 0;   /* 0: not a room reply, or damaged */
    printf("room %llu: you are member %u, the owner is member %u, %u of %u places used, flags 0x%08X\n",
           (unsigned long long)rj.room_id, rj.my_member, rj.owner, rj.members.count, rj.max, rj.flags);
    printf("  external data: %.*s\n", (int)rj.external_len, (const char*)rj.external);
    cur = rj.members;                      /* a copy, so rj.members is still unread afterwards */
    while (psnr_member_next(&cur, &m))
        printf("  member %u  %-16s%s  data=%.*s\n", m.member_id, m.online_id, m.owner ? " (owner)" : "",
               (int)m.data_len, (const char*)m.data);
    return 1;
}

/* psnr_util.h, part 4: find an open room that is not marked started (flags bit 0) */
/* returns 1 and sets *out, 0 if there is none, -1 if the call failed (*err holds an ERROR code, or 0) */
static inline int find_room(psnr_client* c, uint64_t* out, uint32_t* err)
{
    uint16_t start = 0, total = 0;
    do {
        uint8_t body[4];
        psnr_msg r;
        psnr_cursor cur;
        psnr_room room;
        uint16_t got = 0;
        psnr_put16(body, start);
        psnr_put16(body + 2, 10);
        if (call_ok(c, PSNR_SEARCH_ROOMS, body, sizeof body, PSNR_ROOM_LIST, &r, err) != CALL_OK) return -1;
        if (!psnr_room_list_parse(&r, &cur, &total)) { psnr_msg_free(&r); return -1; }
        while (psnr_room_next(&cur, &room)) {
            got++;
            if (!(room.flags & 1u)) {            /* your own convention: bit 0 set means "started" */
                *out = room.room_id;
                psnr_msg_free(&r);
                return 1;
            }
        }
        psnr_msg_free(&r);
        if (got == 0) break;                      /* an empty page: stop, do not loop forever */
        start = (uint16_t)(start + got);
    } while (start < total);
    return 0;
}

/* psnr_util.h, part 5: search, then join, with a short retry */
/* returns 1 joined (reply in *r), 0 nothing open, -1 other failure (*err set when the server refused) */
static inline int join_any(psnr_client* c, blob_t mem, psnr_msg* r, uint32_t* err)
{
    int attempt;
    for (attempt = 0; attempt < 3; attempt++) {
        uint64_t room;
        int f = find_room(c, &room, err);
        if (f <= 0) return f;
        switch (room_join(c, room, mem, r, err)) {
        case CALL_OK: return 1;
        case CALL_REFUSED:
            if (*err == PSNR_E_NOT_FOUND || *err == PSNR_E_ROOM_FULL) continue;   /* someone was quicker: search again */
            return -1;                                                            /* e.g. 6, the limit: tell the player */
        default: return -1;
        }
    }
    return 0;
}

/* psnr_util.h, part 6: owner-only requests */
static inline int room_set(psnr_client* c, uint64_t room, uint8_t which, blob_t data, uint32_t* err)
{
    static uint8_t body[8 + 1 + 2 + BLOB_MAX];
    uint8_t* p = psnr_put64(body, room);
    if (data.n > BLOB_MAX) { *err = PSNR_E_BAD_REQUEST; return CALL_ODD; }
    *p++ = which;
    p = put_blob(p, data);
    return call_done(c, PSNR_SET_ROOM_DATA, body, (uint32_t)(p - body), err);
}

static inline int room_set_flags(psnr_client* c, uint64_t room, uint32_t flags, uint32_t* err)
{
    uint8_t f[4];
    psnr_put32(f, flags);                      /* big-endian, the way the server reads it */
    return room_set(c, room, 2, (blob_t){ f, 4 }, err);
}

static inline int room_kick(psnr_client* c, uint64_t room, uint16_t member, uint32_t* err)
{
    uint8_t body[10];
    psnr_put16(psnr_put64(body, room), member);
    return call_done(c, PSNR_KICK_MEMBER, body, sizeof body, err);
}

/* psnr_util.h, part 7: messages and invite-only rooms */
static inline int room_say(psnr_client* c, uint64_t room, uint16_t to, blob_t data, uint32_t* err)
{
    static uint8_t body[8 + 2 + 2 + BLOB_MAX];
    uint8_t* p = psnr_put16(psnr_put64(body, room), to);
    if (data.n > BLOB_MAX) { *err = PSNR_E_BAD_REQUEST; return CALL_ODD; }
    p = put_blob(p, data);
    return call_done(c, PSNR_ROOM_MESSAGE, body, (uint32_t)(p - body), err);
}

/* mode 0 public, 1 invite-only. code receives the 8-character code (all NUL when public). */
static inline int room_set_access(psnr_client* c, uint64_t room, uint8_t mode, char code[9], uint32_t* err)
{
    uint8_t body[9];
    psnr_msg r;
    int rc;
    *psnr_put64(body, room) = mode;
    rc = call_ok(c, PSNR_SET_ROOM_ACCESS, body, sizeof body, PSNR_ROOM_ACCESS, &r, err);
    if (rc != CALL_OK) return rc;
    if (r.len != 9) { psnr_msg_free(&r); return CALL_ODD; }
    memcpy(code, r.data + 1, 8);               /* data[0] is the mode, then code[8] */
    code[8] = '\0';
    psnr_msg_free(&r);
    return CALL_OK;
}

/* any member may read the code, so anyone in the room can invite */
static inline int room_get_access(psnr_client* c, uint64_t room, char code[9], uint32_t* err)
{
    uint8_t body[8];
    psnr_msg r;
    int rc;
    psnr_put64(body, room);
    rc = call_ok(c, PSNR_GET_ROOM_ACCESS, body, sizeof body, PSNR_ROOM_ACCESS, &r, err);
    if (rc != CALL_OK) return rc;
    if (r.len != 9) { psnr_msg_free(&r); return CALL_ODD; }
    memcpy(code, r.data + 1, 8);
    code[8] = '\0';
    psnr_msg_free(&r);
    return CALL_OK;
}

static inline int room_join_code(psnr_client* c, const char* code, blob_t mem, psnr_msg* r, uint32_t* err)
{
    static uint8_t body[8 + 2 + BLOB_MAX];
    uint8_t* p = body;
    if (strlen(code) != 8 || mem.n > BLOB_MAX) { *err = PSNR_E_BAD_REQUEST; return CALL_ODD; }   /* never send a bad code */
    memcpy(p, code, 8);
    p += 8;
    p = put_blob(p, mem);
    return call_ok(c, PSNR_JOIN_BY_CODE, body, (uint32_t)(p - body), PSNR_ROOM_JOINED, r, err);
}

/* psnr_util.h, part 8: room state that follows the pushes */
#define LOBBY_MAX_MEMBERS 32

typedef struct {
    uint64_t room;
    uint16_t me, owner;
    uint32_t flags;
    int      in_room;
    int      n;
    struct { uint16_t id; char name[PSNR_ONLINE_ID_MAX + 1]; } who[LOBBY_MAX_MEMBERS];
} lobby;

static inline void lobby_from_joined(lobby* L, const psnr_room_joined* rj)
{
    psnr_cursor cur = rj->members;
    psnr_member m;
    memset(L, 0, sizeof *L);
    L->room = rj->room_id; L->me = rj->my_member; L->owner = rj->owner; L->flags = rj->flags; L->in_room = 1;
    while (psnr_member_next(&cur, &m) && L->n < LOBBY_MAX_MEMBERS) {
        L->who[L->n].id = m.member_id;
        memcpy(L->who[L->n].name, m.online_id, sizeof L->who[L->n].name);
        L->n++;
    }
}

static inline void lobby_drop(lobby* L, uint16_t id)
{
    int i;
    for (i = 0; i < L->n; i++)
        if (L->who[i].id == id) { L->who[i] = L->who[--L->n]; return; }
}

/* Apply one push (m->req == 0). Returns 1 if it changed the lobby, 0 if it was not for this room or not understood. */
static inline int lobby_on_push(lobby* L, const psnr_msg* m)
{
    if (!L->in_room || m->len < 8 || psnr_get64(m->data) != L->room) return 0;   /* another room, or too short */
    switch (m->type) {
    case PSNR_MEMBER_JOINED: {
        psnr_member mb;
        if (!psnr_member_parse(m->data + 8, m->len - 8, &mb, NULL) || L->n >= LOBBY_MAX_MEMBERS) return 0;
        L->who[L->n].id = mb.member_id;
        memcpy(L->who[L->n].name, mb.online_id, sizeof L->who[L->n].name);
        L->n++;
        return 1; }
    case PSNR_MEMBER_LEFT:
        if (m->len != 12) return 0;
        lobby_drop(L, psnr_get16(m->data + 8));
        L->owner = psnr_get16(m->data + 10);          /* the only place an owner change is announced */
        return 1;
    case PSNR_ROOM_DATA:
        if (m->len >= 11 && m->data[8] == 2 && psnr_get16(m->data + 9) == 4 && m->len >= 15) {
            L->flags = psnr_get32(m->data + 11);       /* which 2: the blob is the 4 flag bytes */
            return 1;
        }
        return 0;
    case PSNR_KICKED:
        L->in_room = 0;                                 /* you are already out; no MEMBER_LEFT will follow for you */
        return 1;
    default: return 0;                                  /* ROOM_MSG: the title handles it itself */
    }
}

/* psnr_util.h, part 9: one tick of the event loop */
/* Drains everything that is ready. Returns the number of messages handled, or -1 if the connection is lost
 * (after the queue was drained; psnr_dead_reason says why). */
static inline int lobby_tick(psnr_client* c, lobby* L,
                             void (*on_message)(const psnr_msg*, void*), void* user)
{
    int handled = 0;
    for (;;) {
        psnr_msg m;
        int r = psnr_poll(c, &m);
        if (r < 0) return -1;
        if (r == 0) return handled;
        handled++;
        if (m.req == 0) {
            lobby_on_push(L, &m);
            if (on_message && m.type == PSNR_ROOM_MSG) on_message(&m, user);
        } else {
            /* A reply to a psnr_send request, or a late reply of a psnr_call that timed out. Look it up
             * in your table of pending ids; if you have none for it, drop it. */
            fprintf(stderr, "late or unmatched reply 0x%02X for request %u\n", m.type, m.req);
        }
        psnr_msg_free(&m);
    }
}

/* psnr_util.h, part 10: scores */
enum { ORDER_HIGHER_IS_BETTER = 0, ORDER_LOWER_IS_BETTER = 1 };

/* comment: at most 64 bytes. On CALL_OK, *rank is your rank on the board (1 = best). */
static inline int score_record(psnr_client* c, uint32_t board, uint8_t order, int64_t score,
                               blob_t comment, uint32_t* rank, uint32_t* err)
{
    uint8_t body[4 + 1 + 8 + 2 + 64];
    uint8_t* p = psnr_put32(body, board);
    psnr_msg r;
    int rc;
    if (comment.n > 64) { *err = PSNR_E_BAD_REQUEST; return CALL_ODD; }
    *p++ = order;
    p = psnr_put64(p, (uint64_t)score);
    p = put_blob(p, comment);
    rc = call_ok(c, PSNR_RECORD_SCORE, body, (uint32_t)(p - body), PSNR_SCORE_RECORDED, &r, err);
    if (rc != CALL_OK) return rc;
    if (r.len != 4) { psnr_msg_free(&r); return CALL_ODD; }
    *rank = psnr_get32(r.data);
    psnr_msg_free(&r);
    return CALL_OK;
}

/* psnr_util.h, part 11: read rankings */
/* Prints up to `count` rows from rank `start`. Returns the number of rows, or -1 on failure. */
static inline int score_top(psnr_client* c, uint32_t board, uint32_t start, uint16_t count, uint32_t* err)
{
    uint8_t body[10];
    psnr_msg r;
    psnr_cursor cur;
    psnr_rank row;
    uint32_t total = 0;
    int rows = 0;
    psnr_put16(psnr_put32(psnr_put32(body, board), start), count);
    if (call_ok(c, PSNR_GET_RANKING, body, sizeof body, PSNR_RANKING, &r, err) != CALL_OK) return -1;
    if (!psnr_ranking_parse(&r, &cur, &total)) { psnr_msg_free(&r); return -1; }
    while (psnr_rank_next(&cur, &row)) {
        printf("%3u  %-16s %12lld  %.*s  (recorded at unix time %llu)\n", row.rank, row.online_id, (long long)row.score,
               (int)row.comment_len, (const char*)row.comment, (unsigned long long)row.recorded_unix);
        rows++;
    }
    printf("(%u players on the board)\n", total);
    psnr_msg_free(&r);
    return rows;
}

/* "Around me": the rank from score_record is 1-based, so start two ranks above it (never below 1). */
static inline int score_around(psnr_client* c, uint32_t board, uint32_t my_rank, uint32_t* err)
{
    return score_top(c, board, my_rank > 2 ? my_rank - 2 : 1, 5, err);
}

/* psnr_util.h, part 12: ranks of a list of names */
static inline int score_by_names(psnr_client* c, uint32_t board, const char* const* names, uint16_t n, uint32_t* err)
{
    static uint8_t body[4 + 2 + 100 * 16];
    uint8_t* p;
    psnr_msg r;
    psnr_cursor cur;
    psnr_rank row;
    uint16_t i;
    if (n > 100) { *err = PSNR_E_BAD_REQUEST; return CALL_ODD; }
    p = psnr_put16(psnr_put32(body, board), n);
    for (i = 0; i < n; i++) {
        size_t len = strlen(names[i]);
        if (len > PSNR_ONLINE_ID_MAX) { *err = PSNR_E_BAD_REQUEST; return CALL_ODD; }
        memset(p, 0, 16);                          /* NUL padding */
        memcpy(p, names[i], len);
        p += 16;
    }
    if (call_ok(c, PSNR_GET_RANKING_BY_ID, body, (uint32_t)(p - body), PSNR_RANKING, &r, err) != CALL_OK) return CALL_REFUSED;
    if (!psnr_ranking_parse(&r, &cur, NULL)) { psnr_msg_free(&r); return CALL_ODD; }
    while (psnr_rank_next(&cur, &row)) {
        if (row.rank == 0) printf("%-16s no score\n", row.online_id);
        else               printf("%-16s rank %u, score %lld\n", row.online_id, row.rank, (long long)row.score);
    }
    psnr_msg_free(&r);
    return CALL_OK;
}

#endif

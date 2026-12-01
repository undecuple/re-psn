/* lobby.c */
#include "psnr_util.h"

#define COMM "RE-PSN-DEMO"

/* Print one push. m->data starts at room_id; there is no request id in a push. */
static void print_push(const psnr_msg* m)
{
    switch (m->type) {
    case PSNR_MEMBER_JOINED: {
        psnr_member mb;
        if (m->len >= 8 && psnr_member_parse(m->data + 8, m->len - 8, &mb, NULL))
            printf("joined: member %u \"%s\" owner=%u\n", mb.member_id, mb.online_id, mb.owner);
        break; }
    case PSNR_MEMBER_LEFT:
        if (m->len == 12)
            printf("left: member %u, owner now %u\n", psnr_get16(m->data + 8), psnr_get16(m->data + 10));
        break;
    case PSNR_ROOM_DATA:
        if (m->len >= 11) printf("room data which=%u, %u bytes\n", m->data[8], psnr_get16(m->data + 9));
        break;
    case PSNR_ROOM_MSG:
        if (m->len >= 14)
            printf("message from %u to %u: %.*s\n", psnr_get16(m->data + 8), psnr_get16(m->data + 10),
                   (int)psnr_get16(m->data + 12), (const char*)m->data + 14);
        break;
    case PSNR_KICKED: printf("kicked\n"); break;
    default: printf("push 0x%02X\n", m->type);
    }
}

/* Read for up to `secs` seconds, or until `want` pushes were seen (0 = never stop early). -1: connection lost. */
static int pump(psnr_client* c, int secs, int want)
{
    time_t end = time(NULL) + secs;
    int seen = 0;
    while (time(NULL) < end && (!want || seen < want)) {
        psnr_msg m;
        int r = psnr_poll(c, &m);
        if (r < 0) { printf("disconnected (reason %d)\n", psnr_dead_reason(c)); return -1; }
        if (r == 0) { nap_ms(20); continue; }
        if (m.req == 0) { print_push(&m); seen++; }   /* a push */
        psnr_msg_free(&m);                              /* free everything psnr_poll hands you */
    }
    return seen;
}

int main(int argc, char** argv)
{
    psnr_client* c;
    psnr_msg r;
    psnr_room_joined rj;
    uint32_t err;
    int ok;

    if (argc < 4) { fprintf(stderr, "usage: lobby PORT NAME host | lobby PORT NAME join [ROOM_ID]\n"); return 2; }
    c = psnr_connect_timeout("127.0.0.1", (uint16_t)atoi(argv[1]), COMM, argv[2], 0, NULL, NULL, 3000);
    if (!c) { fprintf(stderr, "connect failed (error %d)\n", psnr_connect_error()); return 1; }

    if (!strcmp(argv[3], "host")) {
        char code[9];
        if (room_create(c, 4, 0, STR("mode=1"), NOBLOB, STR("host"), &r, &err) != CALL_OK) {
            fprintf(stderr, "create failed (%u)\n", err);
            return 1;
        }
        if (!psnr_room_joined_parse(&r, &rj)) return 1;
        printf("ROOM %llu\n", (unsigned long long)rj.room_id);   /* the guest reads this */
        fflush(stdout);
        show_room(&r);
        psnr_msg_free(&r);

        pump(c, 10, 2);                                          /* wait for the join and the message */
        room_set_flags(c, rj.room_id, 1, &err);                   /* mark the room as started */
        if (room_set_access(c, rj.room_id, 1, code, &err) == CALL_OK) printf("invite code %s\n", code);
        room_kick(c, rj.room_id, 2, &err);
        pump(c, 1, 0);
        room_leave(c, rj.room_id, &err);
    } else {
        uint64_t room = argc > 4 ? strtoull(argv[4], NULL, 10) : 0;
        if (room)  ok = room_join(c, room, STR("guest"), &r, &err) == CALL_OK;
        else       ok = join_any(c, STR("guest"), &r, &err) == 1;
        if (!ok) { fprintf(stderr, "no room joined (error %u)\n", err); return 1; }
        if (!psnr_room_joined_parse(&r, &rj)) return 1;
        show_room(&r);
        psnr_msg_free(&r);
        room_say(c, rj.room_id, 0, STR("hi"), &err);
        pump(c, 5, 2);                                           /* the flags push, then KICKED */
    }
    psnr_close(c);
    return 0;
}

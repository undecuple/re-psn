/* join_async.c: join a room without psnr_call */
#include "psnr_util.h"

int main(int argc, char** argv)
{
    psnr_client* c;
    lobby L;
    uint8_t body[8 + 2];
    uint8_t* p;
    uint32_t id;
    int done = 0;
    time_t deadline;

    if (argc < 4) { fprintf(stderr, "usage: join_async PORT NAME ROOM_ID\n"); return 2; }
    c = psnr_connect_timeout("127.0.0.1", (uint16_t)atoi(argv[1]), "RE-PSN-DEMO", argv[2], 0, NULL, NULL, 3000);
    if (!c) return 1;
    memset(&L, 0, sizeof L);

    p = psnr_put64(body, strtoull(argv[3], NULL, 10));
    p = psnr_put16(p, 0);                                  /* empty member data */
    id = psnr_send(c, PSNR_JOIN_ROOM, body, (uint32_t)(p - body));
    if (!id) { fprintf(stderr, "send failed\n"); return 1; }

    deadline = time(NULL) + 5;
    while (!done && time(NULL) < deadline) {
        psnr_msg m;
        int r = psnr_poll(c, &m);
        if (r < 0) { fprintf(stderr, "lost: %d\n", psnr_dead_reason(c)); break; }
        if (r == 0) { nap_ms(20); continue; }            /* a frame loop would draw and come back */
        if (m.req == id) {                                /* our reply */
            psnr_room_joined rj;
            if (m.type == PSNR_ERROR && m.len >= 4) printf("refused: %u\n", psnr_get32(m.data));
            else if (m.type == PSNR_ROOM_JOINED && psnr_room_joined_parse(&m, &rj)) {
                lobby_from_joined(&L, &rj);
                printf("in room %llu with %d members, owner %u\n", (unsigned long long)L.room, L.n, L.owner);
            }
            done = 1;
        } else if (m.req == 0) {
            lobby_on_push(&L, &m);                        /* a push that raced the reply */
        }
        psnr_msg_free(&m);
    }
    psnr_close(c);
    return done ? 0 : 1;
}

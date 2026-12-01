/* follow.c */
#include "psnr_util.h"

static void show(const lobby* L)
{
    int i;
    printf("room %llu, owner %u, me %u, flags 0x%X:", (unsigned long long)L->room, L->owner, L->me, L->flags);
    for (i = 0; i < L->n; i++) printf(" %u=%s", L->who[i].id, L->who[i].name);
    printf("\n");
}

static void on_message(const psnr_msg* m, void* user)
{
    (void)user;
    if (m->len >= 14 && (uint32_t)14 + psnr_get16(m->data + 12) <= m->len)
        printf("chat from %u: %.*s\n", psnr_get16(m->data + 8), (int)psnr_get16(m->data + 12), (const char*)m->data + 14);
}

int main(int argc, char** argv)
{
    psnr_client* c;
    psnr_msg r;
    psnr_room_joined rj;
    uint32_t err;
    lobby L;
    time_t end;

    if (argc < 4) { fprintf(stderr, "usage: follow PORT NAME ROOM_ID\n"); return 2; }
    c = psnr_connect_timeout("127.0.0.1", (uint16_t)atoi(argv[1]), "RE-PSN-DEMO", argv[2], 0, NULL, NULL, 3000);
    if (!c) return 1;
    if (room_join(c, strtoull(argv[3], NULL, 10), NOBLOB, &r, &err) != CALL_OK) { fprintf(stderr, "join: %u\n", err); return 1; }
    if (!psnr_room_joined_parse(&r, &rj)) return 1;
    lobby_from_joined(&L, &rj);
    psnr_msg_free(&r);
    show(&L);

    end = time(NULL) + 10;
    while (time(NULL) < end && L.in_room) {
        int n = lobby_tick(c, &L, on_message, NULL);
        if (n < 0) { fprintf(stderr, "connection lost (%d): reconnect and search again\n", psnr_dead_reason(c)); break; }
        if (n > 0) show(&L);
        nap_ms(50);
    }
    if (!L.in_room) printf("no longer in the room\n");
    psnr_close(c);
    return 0;
}

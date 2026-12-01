/* first.c - connect, ask what the server offers, list rooms, close.
 * Build: cc -std=c11 -Wall -Wextra -pedantic -Ivendor first.c vendor/psnr.o -o first
 * Run:   ./first 127.0.0.1 PORT alice */
#include "psnr.h"

#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

int main(int argc, char** argv)
{
    if (argc != 4) {
        fprintf(stderr, "usage: %s HOST PORT NAME\n", argv[0]);
        return 2;
    }
    uint32_t user_id = 0;
    uint8_t public_ip[4] = {0};

    /* "RE-PSN-DEMO" is a made-up title; a real adapter passes the title's own ID. */
    psnr_client* c = psnr_connect_timeout(argv[1], (uint16_t)atoi(argv[2]), "RE-PSN-DEMO", argv[3],
                                          0, &user_id, public_ip, 3000);
    if (!c) {
        /* 0 here means "no HELLO refusal was recorded", not "no error". */
        fprintf(stderr, "connect failed (HELLO error code %d)\n", psnr_connect_error());
        return 1;
    }
    printf("user_id=%" PRIu32 " public_ip=%u.%u.%u.%u relay_flag=%d\n", user_id, public_ip[0], public_ip[1],
           public_ip[2], public_ip[3], psnr_relay_available(c));

    psnr_msg reply;
    int rc = psnr_call(c, PSNR_GET_CAPS, NULL, 0, &reply, 2000);
    if (rc == 1) {
        psnr_caps caps;
        if (reply.type == PSNR_CAPS && psnr_caps_parse(&reply, &caps))
            printf("caps=0x%x version=%.*s\n", (unsigned)caps.bits, (int)caps.version_len, (const char*)caps.version);
        else if (reply.type == PSNR_ERROR && reply.len == 4)
            printf("GET_CAPS refused with ERROR %" PRIu32 "\n", psnr_get32(reply.data));
        psnr_msg_free(&reply); /* ERROR replies are freed too */
    } else {
        printf("GET_CAPS: %s\n", rc == 0 ? "timed out" : "connection lost");
    }

    uint8_t body[4];
    psnr_put16(body, 0);      /* start: 0-based index into the list */
    psnr_put16(body + 2, 10); /* at most ten rooms */
    rc = psnr_call(c, PSNR_SEARCH_ROOMS, body, sizeof body, &reply, 2000);
    if (rc == 1 && reply.type == PSNR_ROOM_LIST) {
        psnr_cursor cur;
        uint16_t total;
        psnr_room room;
        if (psnr_room_list_parse(&reply, &cur, &total)) {
            printf("%u room(s) in total\n", (unsigned)total);
            while (psnr_room_next(&cur, &room))
                printf("  room %" PRIu64 " owner=%s %u/%u\n", room.room_id, room.owner, room.cur, room.max);
        }
    }
    if (rc == 1) psnr_msg_free(&reply);

    psnr_close(c);
    return 0;
}

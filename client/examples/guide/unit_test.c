/* unit: unit_test */
#include "psnr.h"

#include <assert.h>
#include <stdio.h>
#include <string.h>

int main(void)
{
    /* member: member_id u16, user_id u32, online_id[16], ip[4], p2p_port u16, owner u8, data blob (u16 + bytes) */
    uint8_t e[2 + 4 + 16 + 4 + 2 + 1 + 2 + 3], *p = e;
    psnr_member m;
    size_t used = 0, cut;
    memset(e, 0, sizeof(e));
    p = psnr_put16(p, 7);
    p = psnr_put32(p, 1234);
    memcpy(p, "alice", 5); p += 16;
    p[0] = 10; p[1] = 0; p[2] = 0; p[3] = 5; p += 4;
    p = psnr_put16(p, 40001);
    *p++ = 1;
    p = psnr_put16(p, 3);
    memcpy(p, "abc", 3);

    assert(psnr_member_parse(e, sizeof(e), &m, &used) == 1);
    assert(used == sizeof(e) && m.member_id == 7 && m.user_id == 1234 && m.p2p_port == 40001);
    assert(!strcmp(m.online_id, "alice") && m.ip[0] == 10 && m.ip[3] == 5 && m.owner == 1);
    assert(m.data_len == 3 && !memcmp(m.data, "abc", 3));
    for (cut = 0; cut < sizeof(e); cut++) assert(psnr_member_parse(e, cut, &m, NULL) == 0);
    puts("decoder ok");
    return 0;
}

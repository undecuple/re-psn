/* scores.c */
#include "psnr_util.h"

int main(int argc, char** argv)
{
    const uint32_t board = 7;
    psnr_client *a, *b;
    uint32_t rank, err;
    const char* names[3] = { "ada", "bob", "nobody" };

    if (argc < 2) { fprintf(stderr, "usage: scores PORT\n"); return 2; }
    a = psnr_connect_timeout("127.0.0.1", (uint16_t)atoi(argv[1]), "RE-PSN-DEMO", "ada", 0, NULL, NULL, 3000);
    b = psnr_connect_timeout("127.0.0.1", (uint16_t)atoi(argv[1]), "RE-PSN-DEMO", "bob", 0, NULL, NULL, 3000);
    if (!a || !b) return 1;

    /* the first record on the board says "lower is better" (a lap time in ms), and that stays */
    if (score_record(a, board, ORDER_LOWER_IS_BETTER, 100, STR("lap 1"), &rank, &err) == CALL_OK) printf("ada 100: rank %u\n", rank);
    if (score_record(a, board, ORDER_LOWER_IS_BETTER, 120, STR("worse"), &rank, &err) == CALL_OK) printf("ada 120: rank %u (old best stands)\n", rank);
    /* bob passes the other order: it is ignored, the board stays "lower is better" */
    if (score_record(b, board, ORDER_HIGHER_IS_BETTER, 90, STR("bob"), &rank, &err) == CALL_OK) printf("bob 90: rank %u\n", rank);
    if (score_record(a, board, ORDER_LOWER_IS_BETTER, 90, STR("tie"), &rank, &err) == CALL_OK) printf("ada 90: rank %u (ties go to the earlier)\n", rank);

    score_top(a, board, 1, 10, &err);
    score_by_names(a, board, names, 3, &err);
    psnr_close(a);
    psnr_close(b);
    return 0;
}

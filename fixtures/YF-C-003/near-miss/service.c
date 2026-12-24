#define BUF_LEN 16
enum { EXTRA_LEN = 8, K_FIXED_LEN = 4 };

static int alloca(int n) { return n; }

void fixed_arrays(void) {
    int a[BUF_LEN];
    char b[EXTRA_LEN];
    int c[K_FIXED_LEN];
    (void)a;
    (void)b;
    (void)c;
}

void local_same_name(void) {
    int x = alloca(4);
    (void)x;
}
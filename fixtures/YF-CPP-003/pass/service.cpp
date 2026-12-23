#include <string.h>
struct Plain { int x; };
void f(const void *src) { Plain p; memcpy(&p, src, sizeof p); }

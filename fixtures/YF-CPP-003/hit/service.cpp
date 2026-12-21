#include <string.h>
struct Packet { Packet() {} int x; };
void f(const void *src) { Packet p; memcpy(&p, src, sizeof p); }

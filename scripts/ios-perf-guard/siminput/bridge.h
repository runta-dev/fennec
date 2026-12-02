#include <stdint.h>
int simulator_open(const char *developer, const char *udid);
int simulator_key(unsigned int usage);
uint64_t simulator_presentations(void);
int simulator_frame(unsigned char *bytes, int capacity, int left, int top, int *width, int *height);

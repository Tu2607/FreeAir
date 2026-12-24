#include <stddef.h>
#include <stdint.h>

typedef struct {
    char width[256], height[256];
} Saved;
int parseSaved(const void *bytes, size_t length, Saved *result);

typedef struct {
    char name[256];
    uint32_t vendor, model;
    size_t width, height;
    double hz;
} DisplayInfo;
DisplayInfo mainDisplay(void);

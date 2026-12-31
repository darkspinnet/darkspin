#pragma once
#include <windows.h>
#include <stdint.h>

typedef struct map_value {
    void* object_interface;
    uint32_t type;
    union { double number; void* object; unsigned char is_true; const char* text; } data;
} map_value;

int fang_control_map_install(HMODULE executable);
int fang_control_deployment_install(HMODULE executable);
void fang_survival_round(unsigned round);
void fang_destination_init(BYTE* base);
void fang_destination_update(map_value* controller, map_value* root, int is_home);

#include "arsenal/holiday.h"
#include "client103/image.h"
#include "hook.h"

#include <math.h>

/* Build 103 664100 passes a 56-byte transform to 663EE0. Mode 1 retains
 * the effect under the fourth argument until 663AF0 stops that key. */
typedef struct holiday_transform {
    uint16_t flags, revision;
    float position[3], scale, rotation[9];
} holiday_transform;
_Static_assert(sizeof(holiday_transform) == 56, "build 103 effect transform");

typedef void (FANG_THISCALL* collection_fn)(BYTE*);
typedef BYTE* (__cdecl* service_fn)(void);
typedef BYTE* (FANG_THISCALL* start_fn)(BYTE*, uint32_t, int, const holiday_transform*, uint32_t);
typedef BYTE* (FANG_THISCALL* find_fn)(BYTE*, uint32_t);
typedef void (FANG_THISCALL* stop_fn)(BYTE*, uint32_t, int);

/* Build 103 front_end_ship_objects places lobby_hangingpipes_01 under
 * bendpipe markers 30, 37 and 46. Offset the strand origins for their sag
 * and bring the left group forward to clear the ship geometry. */
static const struct {
    uint32_t effect;
    float x, y, z, yaw;
} strands[] = {
    {0x15409351, 159.10f, 22.25f, 271.70f, -84.00f},
    {0x15f8ac45, 168.80f, 28.50f, 273.85f, -81.00f},
    {0x3ea7a4bc, 191.75f, 20.35f, 272.40f, -60.00f},
    {0x98616d48, 169.90f, 48.75f, 275.95f, -38.00f},
    {0x73729472, 159.92f, 65.16f, 273.78f, -34.00f},
    {0xea2a5efb, 145.43f, 75.94f, 274.95f, -57.00f},
};

enum { strand_count = sizeof(strands) / sizeof(strands[0]), first_key = 0x44534800 };
static fang_hook_set hooks;
static BYTE* base;
static BYTE* owner;
static BYTE* instances[strand_count];

static void FANG_THISCALL enter_arsenal(BYTE* controller) {
    ((collection_fn)(base + 0x1aca0))(controller);
    if (owner || !controller || controller != *(BYTE**)(base + 0xdbeaa0)) return;
    BYTE* manager = ((service_fn)(base + 0x264290))();
    if (!manager || !((service_fn)(base + 0x3aec80))()) return;
    owner = controller;
    unsigned int count = 0;
    for (unsigned int i = 0; i < strand_count; ++i) {
        uint32_t key = first_key + i;
        if (((find_fn)(base + 0x263b50))(manager, key)) continue;
        float angle = strands[i].yaw * 0.01745329252f;
        float c = cosf(angle), s = sinf(angle);
        holiday_transform transform = {
            7, 3, {strands[i].x, strands[i].y, strands[i].z}, 0.92f,
            {c, -s, 0, s, c, 0, 0, 0, 1}
        };
        BYTE* instance = ((start_fn)(base + 0x263ee0))(manager, strands[i].effect, 1, &transform, key);
        if (instance && instance == ((find_fn)(base + 0x263b50))(manager, key)) {
            instances[i] = instance;
            ++count;
        }
    }
    trace_client_state("arsenal_holiday_started", count);
}

static void FANG_THISCALL leave_arsenal(BYTE* controller) {
    if (owner && owner == controller) {
        BYTE* manager = ((service_fn)(base + 0x264290))();
        owner = NULL;
        for (unsigned int i = 0; i < strand_count; ++i) {
            uint32_t key = first_key + i;
            if (manager && instances[i] && instances[i] == ((find_fn)(base + 0x263b50))(manager, key)) {
                ((stop_fn)(base + 0x263af0))(manager, key, 1);
            }
            instances[i] = NULL;
        }
    }
    ((collection_fn)(base + 0x18d60))(controller);
}

int fang_install_arsenal_holiday(HMODULE executable) {
    static const BYTE start[] = {0x83, 0xec, 0x0c, 0x53, 0x56, 0x8b, 0xd9};
    static const BYTE find[] = {0x83, 0xec, 0x08, 0x56, 0x8d, 0x71, 0x08};
    static const BYTE stop[] = {0x83, 0xec, 0x08, 0x56, 0x57, 0x8d, 0x71, 0x08};
    fang_client103_image image;
    if (!fang_client103_image_open(executable, 0x105db68, &image)) return 0;
    if (!fang_client103_expect(&image, "holiday", "start", 0x263ee0, start, sizeof(start),
            "103 663EE0 positioned effect") ||
        !fang_client103_expect(&image, "holiday", "find", 0x263b50, find, sizeof(find),
            "103 663B50 retained instance") ||
        !fang_client103_expect(&image, "holiday", "stop", 0x263af0, stop, sizeof(stop),
            "103 663AF0 release by key")) return 0;
    base = image.base;
    fang_hook_begin(&hooks, "arsenalHoliday");
    if (!fang_hook_call(&hooks, "leave", base + 0x19e4b, base + 0x18d60, leave_arsenal,
            "103 419E40 closes collection before deleting controller") ||
        !fang_hook_call(&hooks, "enter", base + 0x1b4ce, base + 0x1aca0, enter_arsenal,
            "103 41B480 constructs collection and loads hero slots")) {
        if (!fang_hook_rollback(&hooks)) trace_client_state("arsenal_holiday_rollback_failed", 1);
        return 0;
    }
    fang_hook_commit(&hooks);
    return 1;
}

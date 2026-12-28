#include "shop/shop.h"
#include "client103/bootstrap.h"
#include "client103/shop.h"
#include "hook.h"

#include <stdint.h>
#include <string.h>

typedef unsigned char (FANG_THISCALL *shop_editor_part_fn)(void*, const BYTE*, int);
static shop_editor_part_fn native_editor_part;
static fang_hook_set inventory_hooks;

typedef void (__cdecl *inventory_tick_fn)(BYTE*);
static inventory_tick_fn native_inventory_tick;
static controlled_player_fn inventory_player;
static fang_hook_set mission_dna_hooks;

static void refresh_mission_dna(BYTE* controller) {
    // Build 103 selects vendor mode at 42F254. Its balance setter also writes the account.
    if (!controller || !controller[0x08] || controller[0x0a] || !controller[0x578]) {
        return;
    }
    const BYTE* player = (const BYTE*)inventory_player();
    if (!readable_range(player, 0x124c) || !*(const uint32_t*)(player + 0x1238)) {
        return;
    }
    // Build 103 registers LabsPlayer.mDNA at F3FA6D. Only dirty the inventory counter.
    uint32_t dna = *(const uint32_t*)(player + 0x1248);
    uint32_t* displayed = (uint32_t*)(controller + FANG_CLIENT103_SHOP_CONTROLLER_DNA);
    if (*displayed != dna) {
        *displayed = dna;
        controller[0x0c] = 1;
    }
}

static void __cdecl mission_inventory_tick(BYTE* controller) {
    refresh_mission_dna(controller);
    native_inventory_tick(controller);
}

int fang_install_mission_dna(HMODULE executable) {
    static const BYTE counter_read[] = {0x8b, 0x46, 0x24, 0x50};
    static const BYTE counter_dirty[] = {0x80, 0x7e, 0x0c, 0x00, 0x74, 0x07};
    fang_client103_image image;
    if (!fang_client103_image_open(executable, 0, &image) ||
        !fang_client103_expect(&image, "missionDNA", "counterRead", 0x34f4d,
            counter_read, sizeof(counter_read), "build103: inventory DNA formatter") ||
        !fang_client103_expect(&image, "missionDNA", "counterDirty", 0x357d7,
            counter_dirty, sizeof(counter_dirty), "build103: inventory redraw flag")) {
        return 0;
    }
    inventory_player = (controlled_player_fn)fang_client103_at(&image, FANG103_ORIGINAL_CONTROLLED_PLAYER_RVA, 1);
    native_inventory_tick = (inventory_tick_fn)fang_client103_at(&image, 0x37a60, 1);
    if (!inventory_player || !native_inventory_tick) return 0;
    fang_hook_begin(&mission_dna_hooks, "missionDNA");
    if (!fang_hook_call(&mission_dna_hooks, "inventoryTick", image.base + 0x2ac88,
            (void*)native_inventory_tick, (void*)mission_inventory_tick,
            "build103: GameUI inventory update 0042AC88 -> 00437A60")) {
        if (!fang_hook_rollback(&mission_dna_hooks)) {
            trace_client_state("mission_dna_rollback_failed", 1);
        }
        return 0;
    }
    fang_hook_commit(&mission_dna_hooks);
    return 1;
}

// Modifies: admits owned inventory entries to the native palette operation and rejects market entries.
static unsigned char FANG_THISCALL shop_editor_part(void* palette,
    const BYTE* entry, int is_update) {
    /* Build 103 sub_4BDFF0 checks genesis, class and equipped hero but not
     * market status. Both palette construction and incremental updates must
     * exclude unpurchased offers and sold items. Native code still owns the
     * handling of parts attached to the hero currently being edited. */
    if (!readable_range(entry, 80) || *(const unsigned int*)(entry + 32) != 0) {
        return 0;
    }
    return native_editor_part(palette, entry, is_update);
}

/* At 431DC0 EDI is the live inventory entry. Replace only the Sell Value
 * localization selection; the existing half-cost math and server quote
 * bridge remain intact. 097AA9A1 is the client's normal purchase Cost text. */
// Reads/modifies: selects the Cost or Sell Value localization ID in EAX from the live inventory entry.
static void __attribute__((naked)) shop_cost_label(void) {
    __asm__(
        "pushfl\n"
        "mov $0x0b638b18, %eax\n"
        "test %edi, %edi\n"
        "jz 1f\n"
        "cmpl $1, 32(%edi)\n"
        "jne 1f\n"
        "mov $0x097aa9a1, %eax\n"
        "1: popfl\n"
        "ret\n");
}

// Modifies: patches editor inventory admission and offer cost labels with rollback on failure.
int fang_install_shop_inventory(HMODULE executable) {
    static const unsigned int editor_calls[] = {0xBE2C6, 0xBE758, 0xBFE69, 0xC0457};
    static const BYTE label_signature[] = {0xB8, 0x18, 0x8B, 0x63, 0x0B};
    BYTE* base = (BYTE*)executable;
    BYTE* label = base + 0x31DC0;
    BYTE replacement[5] = {0xE8, 0, 0, 0, 0};
    unsigned int index;
    int32_t relative;
    native_editor_part = (shop_editor_part_fn)(base + 0xC8E20);
    if (sizeof(void*) != 4 || !readable_range(label, 5) ||
        memcmp(label, label_signature, 5) != 0) {
        return 0;
    }
    for (index = 0; index < 4; ++index) {
        BYTE* call = base + editor_calls[index];
        if (!readable_range(call, 5) || call[0] != 0xE8) {
            return 0;
        }
        memcpy(&relative, call + 1, 4);
        if (call + 5 + relative != (BYTE*)native_editor_part) {
            return 0;
        }
    }
    fang_hook_begin(&inventory_hooks, "shopInventory");
    for (index = 0; index < 4; ++index) {
        if (!fang_hook_call(&inventory_hooks, "editorPart", base + editor_calls[index],
            native_editor_part, shop_editor_part, "build103: existing editor part CALL target")) {
            goto rollback;
        }
    }
    relative = (int32_t)((BYTE*)shop_cost_label - (label + 5));
    memcpy(replacement + 1, &relative, 4);
    if (!fang_hook_bytes(&inventory_hooks, "costLabel", label, label_signature,
        replacement, sizeof(replacement), "build103: existing cost label MOV signature")) {
        goto rollback;
    }
    fang_hook_commit(&inventory_hooks);
    return 1;
rollback:
    if (!fang_hook_rollback(&inventory_hooks)) {
        trace_client_state("shop_inventory_rollback_failed", 1);
    }
    return 0;
}

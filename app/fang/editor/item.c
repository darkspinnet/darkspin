#include "editor/editor.h"
#include "hook.h"
#if FANG_SCENARIO
#include "scenario/control_input.h"
#endif

#include <stdint.h>
#include <string.h>

typedef int (FANG_THISCALL *editor_available_fn)(BYTE*, const BYTE*, BYTE*);
typedef void (FANG_THISCALL *editor_message_fn)(BYTE*, unsigned int, unsigned int, int);
typedef void* (__cdecl *editor_account_fn)(void);
typedef const BYTE* (FANG_THISCALL *editor_entry_fn)(void*, unsigned int, unsigned int);
typedef unsigned char (FANG_THISCALL *editor_active_fn)(const BYTE*);

static editor_available_fn native_editor_available;
static editor_message_fn native_editor_message;
static editor_account_fn native_editor_account;
static editor_entry_fn native_editor_entry;
static editor_active_fn native_editor_active;
static uint64_t editor_last_reserved_id;

/* Build 103 sub_69C050/sub_69D010 expose the part vector at [24,28)
 * on the live model at editor +176. Physical IDs occupy [40,48). */
static int editor_part_has_item(const BYTE* part, uint64_t item_id) {
    uint64_t attached_id;
    if (!readable_range(part, 48)) {
        return -1;
    }
    memcpy(&attached_id, part + 40, sizeof(attached_id));
    return attached_id == item_id;
}

enum { editor_root_match = 1, editor_attachment_match = 2 };

static int editor_model_match(const BYTE* model, uint64_t item_id) {
    const BYTE* const* parts;
    const BYTE* const* end;
#if FANG_SCENARIO
    int has_hidden_match = 0;
#endif
    if (model == NULL) {
        return 0;
    }
    if (!readable_range(model, 32)) {
        return -1;
    }
    parts = *(const BYTE* const**)(model + 24);
    end = *(const BYTE* const**)(model + 28);
    if ((uintptr_t)end < (uintptr_t)parts ||
        ((uintptr_t)end - (uintptr_t)parts) % sizeof(*parts) != 0 ||
        ((uintptr_t)end - (uintptr_t)parts) / sizeof(*parts) > 4096 ||
        (parts != end && !readable_range(parts, (uintptr_t)end - (uintptr_t)parts))) {
        return -1;
    }
    for (; parts != end; ++parts) {
        const BYTE* part = *parts;
        const BYTE* const* children;
        const BYTE* const* child_end;
        int is_present;
        if (part == NULL) {
            continue;
        }
        if (!readable_range(part, 61)) {
            return -1;
        }
        /* Build 103 sub_4BEC30 skips hidden parts before resolving IDs.
         * sub_6CAFC0 can hide a +992 counterpart without unequipping it. */
        if (!native_editor_active(part)) {
#if FANG_SCENARIO
            if (editor_part_has_item(part, item_id) > 0) {
                has_hidden_match = 1;
            }
#endif
            continue;
        }
        is_present = editor_part_has_item(part, item_id);
        if (is_present != 0) {
            return is_present < 0 ? -1 : editor_root_match;
        }
        /* sub_4CC100 checks children of active parents without a child visibility test. */
        if (!readable_range(part, 844)) {
            return -1;
        }
        children = *(const BYTE* const**)(part + 836);
        child_end = *(const BYTE* const**)(part + 840);
        if ((uintptr_t)child_end < (uintptr_t)children ||
            ((uintptr_t)child_end - (uintptr_t)children) % sizeof(*children) != 0 ||
            ((uintptr_t)child_end - (uintptr_t)children) / sizeof(*children) > 4096 ||
            (children != child_end && !readable_range(children, (uintptr_t)child_end - (uintptr_t)children))) {
            return -1;
        }
        for (; children != child_end; ++children) {
            if (*children == NULL) {
                continue;
            }
            is_present = editor_part_has_item(*children, item_id);
            if (is_present != 0) {
                return is_present < 0 ? -1 : editor_attachment_match;
            }
        }
    }
#if FANG_SCENARIO
    if (has_hidden_match && fang_control_editor_dragging()) {
        trace_client_state("scenario_editor_hidden_only", (unsigned int)item_id);
    }
#endif
    return 0;
}

// Modifies: populates native unavailable-item error messages and returns the locked result.
static int editor_item_locked(BYTE* error) {
    if (error != NULL && readable_range(error, 48)) {
        /* Same unavailable-item message and validation result as 4C39D0. */
        native_editor_message(error, 1231813414, 0x103, 0);
        native_editor_message(error + 20, 1231813414, 0x103, 0);
        *(unsigned int*)(error + 44) = 583304543;
    }
    return 2;
}

// Reads/modifies: checks ownership and live reservations, updates diagnostics, and delegates native validation or writes a locked error.
static int FANG_THISCALL editor_available(BYTE* collection, const BYTE* item, BYTE* error) {
    const BYTE* editor;
    const BYTE* entry;
    void* account;
    uint64_t item_id;
    int match;
    if (!readable_range(collection, 60) || !readable_range(item, 124)) {
        return editor_item_locked(error);
    }
    memcpy(&item_id, item + 112, sizeof(item_id));
    if (item_id == 0) {
        return native_editor_available(collection, item, error);
    }
    account = native_editor_account();
    if (account == NULL) {
        return editor_item_locked(error);
    }
    entry = native_editor_entry(account, (unsigned int)item_id, (unsigned int)(item_id >> 32));
    if (!readable_range(entry, 80) || *(const unsigned int*)(entry + 32) != 0) {
        return editor_item_locked(error);
    }
    editor = *(const BYTE**)(collection + 56);
    if (!readable_range(editor, 180)) {
        return native_editor_available(collection, item, error);
    }
    match = editor_model_match(*(const BYTE**)(editor + 176), item_id);
    if (match != 0) {
#if FANG_SCENARIO
        if (fang_control_editor_dragging()) {
            const char* reason = match < 0 ? "scenario_editor_unknown" :
                match == editor_attachment_match ? "scenario_editor_attachment" : "scenario_editor_active";
            trace_client_state(reason, (unsigned int)item_id);
        }
#endif
        if (editor_last_reserved_id != item_id) {
            trace_client_state(match < 0 ? "editor_item_model_invalid" :
                "editor_item_reserved", (unsigned int)item_id);
            editor_last_reserved_id = item_id;
        }
        /* An unreadable model is not evidence that this item is equipped.
         * Keep the native stock/eligibility result in that case. */
        if (match < 0) {
            return native_editor_available(collection, item, error);
        }
        return editor_item_locked(error);
    }
    editor_last_reserved_id = 0;
#if FANG_SCENARIO
    int result = native_editor_available(collection, item, error);
    if (fang_control_editor_dragging()) {
        trace_client_state("scenario_editor_item_id", (unsigned int)item_id);
        trace_client_state("scenario_editor_native_result", (unsigned int)result);
    }
    return result;
#else
    return native_editor_available(collection, item, error);
#endif
}

// Modifies: binds editor helpers and replaces the native item availability callback.
int fang_install_editor_item(HMODULE executable) {
    BYTE* base = (BYTE*)executable;
    void** available = (void**)(base + 0xBD9FB4);
    if (sizeof(void*) != 4 || !readable_range(available, sizeof(*available)) ||
        *available != base + 0xC39D0) {
        return 0;
    }
    native_editor_available = (editor_available_fn)(base + 0xC39D0);
    native_editor_message = (editor_message_fn)(base + 0x3AE8A0);
    native_editor_account = (editor_account_fn)(base + 0xE5AC0);
    native_editor_entry = (editor_entry_fn)(base + 0xC0FD0);
    native_editor_active = (editor_active_fn)(base + 0x2A2470);
    return patch_pointer(available, native_editor_available, editor_available);
}

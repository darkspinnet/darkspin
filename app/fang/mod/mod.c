#include "mod/mod.h"
#include "hook.h"

#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <wchar.h>

/* Build-103 compatibility: mount read-only Spore databases behind the
 * game's own resources. Appearance selection remains server-owned. No package
 * bytes or client defaults are changed. DBBF resources use an in-memory DBPF
 * index and source-backed stream. Called only on the native update thread.
 * Source: build-103 package construction at RE source line 990740 and native
 * AddDatabase calls at vtable offset 80 (e.g. RE source line 939115).
 */
typedef void* (__cdecl* mod_manager_fn)(void);
typedef void* (__cdecl* mod_allocate_fn)(unsigned int, const char*, unsigned int);
typedef void* (FANG_THISCALL* mod_construct_fn)(void*, const wchar_t*, void*);
typedef void (FANG_THISCALL* mod_ref_fn)(void*);
typedef void (FANG_THISCALL* mod_initialize_fn)(void*);
typedef void (FANG_THISCALL* mod_path_fn)(void*, const wchar_t*);
typedef unsigned char (FANG_THISCALL* mod_open_fn)(void*, int, int, int);
typedef unsigned char (FANG_THISCALL* mod_add_fn)(void*, int, void*, int);

static int mod_state;
static unsigned int mod_attempts;
static wchar_t mod_manifest[32768];

// Reads: checks readable native code bytes against an expected signature.
static int mod_signature(BYTE* base, unsigned int offset, const BYTE* bytes, size_t count) {
    return readable_range(base + offset, count) && memcmp(base + offset, bytes, count) == 0;
}

// Reads: validates pointer width and native package and stream interfaces for the supported client.
static int mod_supported(BYTE* base) {
    static const BYTE allocator[] = {0x56, 0xe8, 0x3a, 0x59, 0x02, 0x00};
    static const BYTE constructor[] = {0x53, 0x56, 0x8b, 0xf1};
    void** stream_methods = (void**)(base + 0xc3f238);
    void** database_methods = (void**)(base + 0xc48e60);
    return sizeof(void*) == 4 &&
        mod_signature(base, 0x6efda0, allocator, sizeof(allocator)) &&
        mod_signature(base, 0x71b640, constructor, sizeof(constructor)) &&
        readable_range(base + 0x3aeb70, 6) &&
        base[0x3aeb70] == 0xa1 && base[0x3aeb75] == 0xc3 &&
        readable_range(stream_methods, 60) &&
        stream_methods[7] == base + 0x6f23d0 &&
        stream_methods[10] == base + 0x6f2550 &&
        stream_methods[12] == base + 0x6f25e0 &&
        readable_range(database_methods, 108) &&
        database_methods[6] == base + 0x71a2c0 &&
        database_methods[26] == base + 0x71a590;
}

// Reads/modifies: allocates a native database, attaches a source or private memory stream, and registers it with the resource manager.
static int mod_mount(BYTE* base, void* manager, const wchar_t* path, int priority, unsigned int index,
    const BYTE* payload, unsigned int size) {
    mod_allocate_fn allocate = (mod_allocate_fn)(base + 0x6efda0);
    mod_construct_fn construct = (mod_construct_fn)(base + 0x71b640);
    void* allocation = allocate(904, "Darkspin/SporeMod", 0);
    void* database;
    void* reference;
    void** methods;
    void** ref_methods;
    void** manager_methods;
    unsigned char is_added = 0;
    if (!allocation) return 0;
    database = construct(allocation, NULL, NULL);
    if (!database || !readable_range(database, 8)) return 0;
    reference = (BYTE*)database + 4;
    methods = *(void***)database;
    ref_methods = *(void***)reference;
    manager_methods = *(void***)manager;
    if (!readable_range(methods, 48) || !readable_range(ref_methods, 8) ||
        !readable_range(manager_methods, 84)) return 0;
    ((mod_ref_fn)ref_methods[0])(reference);
    ((mod_initialize_fn)methods[1])(database);
    ((mod_path_fn)methods[11])(database, index == 11 ? L"DarkspinModEditorEnvironment.memory.package" :
        index == 10 ? L"DarkspinModEditorScene.memory.package" :
        payload ? L"DarkspinModEditorMusic.memory.package" : path);
    if (index == 11 ? !fang_mod_attach_environment(database, path) :
        index == 10 ? !fang_mod_attach_scene(database, path) :
        payload ? !fang_mod_attach_memory(database, path, payload, size) :
        fang_mod_attach_dbbf(database, path, index) < 0) {
        ((mod_ref_fn)ref_methods[1])(reference);
        return 0;
    }
    /* File access 1 is read-only; native disposition 6 opens an existing file. */
    if (((mod_open_fn)methods[6])(database, 1, 6, 0)) {
        is_added = ((mod_add_fn)manager_methods[20])(manager, 1, database, priority);
        if (!is_added) trace_client_state("mod_database_register_failed", index);
    } else {
        trace_client_state("mod_database_open_failed", index);
    }
    ((mod_ref_fn)ref_methods[1])(reference);
    return is_added != 0;
}

static char* level_string(BYTE** cursor, BYTE* end) {
    char* start = (char*)*cursor;
    BYTE* zero = memchr(start, 0, end - *cursor);
    if (!zero || zero - *cursor > 1024) return NULL;
    *cursor = zero + 1;
    return start;
}

/* Build 103 sub_9C8A50 registers 40-byte records through sub_9C8990.
 * Reconstruct pointers from the bounded tail, never trust serialized addresses. */
static int register_level_catalog(BYTE* base, BYTE* data, DWORD size) {
    typedef void (__cdecl* register_fn)(void*);
    typedef void* (__cdecl* lookup_fn)(const char*);
    DWORD count, i, j, added = 0;
    BYTE* cursor;
    BYTE* end = data + size;
    if (size < 8 || sizeof(void*) != 4) return 0;
    count = ((DWORD*)data)[1];
    if (!count || count > (size - 8) / 40) return 0;
    cursor = data + 8 + count * 40;
    for (i = 0; i < count; ++i) {
        DWORD* record = (DWORD*)(data + 8 + i * 40);
        char* name = level_string(&cursor, end);
        char* source = level_string(&cursor, end);
        const char* suffix = name ? strchr(name, '.') : NULL;
        DWORD* tags;
        if (!record[0] || !record[7] || !suffix || !source || !*source ||
            (_stricmp(suffix, ".Level") && _stricmp(suffix, ".Markerset") && _stricmp(suffix, ".Noun"))) return 0;
        record[0] = (DWORD)(uintptr_t)name;
        record[7] = (DWORD)(uintptr_t)source;
        if (record[9] > (DWORD)(end - cursor) / 4) return 0;
        tags = (DWORD*)cursor;
        record[8] = (DWORD)(uintptr_t)tags;
        cursor += record[9] * 4;
        for (j = 0; j < record[9]; ++j) {
            char* tag = level_string(&cursor, end);
            if (!tag) return 0;
            tags[j] = (DWORD)(uintptr_t)tag;
        }
    }
    if (cursor != end) return 0;
    for (i = 0; i < count; ++i) {
        DWORD* record = (DWORD*)(data + 8 + i * 40);
        const char* name = (const char*)(uintptr_t)record[0];
        lookup_fn lookup = (lookup_fn)(base + 0x5c5f20);
        if (!lookup(name)) {
            ((register_fn)(base + 0x5c8990))(record);
            if (!lookup(name)) return 0;
            ++added;
        }
    }
    trace_client_state("addon_catalog_added", added);
    return 1;
}

static int load_level_catalog(BYTE* base, const wchar_t* path) {
    HANDLE r = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, NULL, OPEN_EXISTING, 0, NULL);
    DWORD size, bytes = 0;
    BYTE* data;
    int loaded = 0;
    if (r == INVALID_HANDLE_VALUE) return 0;
    size = GetFileSize(r, NULL);
    data = size && size <= 2097152 ? HeapAlloc(GetProcessHeap(), 0, size) : NULL;
    if (data) {
        if (ReadFile(r, data, size, &bytes, NULL) && bytes == size)
            loaded = register_level_catalog(base, data, size);
        HeapFree(GetProcessHeap(), 0, data);
    }
    CloseHandle(r);
    return loaded;
}

static int mount_levels(BYTE* base, void* manager, wchar_t* path) {
    static const BYTE lookup[] = {0x83,0xec,0x0c,0x8b,0x44,0x24,0x10,0x56,0x6a,0x01,0x68,0xc5};
    static const BYTE insert[] = {0x53,0x8b,0x5c,0x24,0x08,0x56,0x57,0x8b,0x3b,0x57,0xe8,0x81};
    unsigned int i, count = 0;
    wchar_t key[32];
    if (!GetPrivateProfileStringW(L"levels", L"package1", L"", path, 32768, mod_manifest)) return 1;
    if (!mod_signature(base, 0x5c5f20, lookup, sizeof(lookup)) ||
        !mod_signature(base, 0x5c8990, insert, sizeof(insert))) {
        trace_client_state("addon_catalog_unsupported", 1);
        return 0;
    }
    for (i = 1; i <= 6; ++i) {
        _snwprintf(key, 32, L"package%u", i);
        if (!GetPrivateProfileStringW(L"levels", key, L"", path, 32768, mod_manifest)) break;
        if (!mod_mount(base, manager, path, 2000 + (int)i, i + 11, NULL, 0)) return 0;
        trace_client_state("addon_package_mounted", i);
        ++count;
    }
    if (count % 3) return 0;
    for (i = 1; i <= count / 3; ++i) {
        _snwprintf(key, 32, L"catalog%u", i);
        if (!GetPrivateProfileStringW(L"levels", key, L"", path, 32768, mod_manifest) ||
            !load_level_catalog(base, path)) return 0;
        trace_client_state("addon_catalog_ready", i);
    }
    return 1;
}

// Reads/modifies: advances Mod updates, mounts configured resources once, installs native compatibility hooks, and records initialization state and traces.
void fang_update_mod(void) {
    BYTE* base;
    void* manager;
    unsigned int mounted = 0;
    unsigned int failed = 0;
    unsigned int audio_count = 0;
    unsigned int index;
    wchar_t path[32768];
    wchar_t key[32];
    fang_mod_update_dance();
    fang_mod_update_editor();
    if (mod_state == 2) return;
    if (mod_state == 0) {
        DWORD length = GetEnvironmentVariableW(L"DARKSPIN_MOD_MANIFEST", mod_manifest,
            sizeof(mod_manifest) / sizeof(wchar_t));
        if (length == 0 || length >= sizeof(mod_manifest) / sizeof(wchar_t)) {
            mod_state = 2;
            return;
        }
        if (GetPrivateProfileIntW(L"mod", L"version", 0, mod_manifest) != 1) {
            trace_client_state("mod_manifest_rejected", 1);
            mod_state = 2;
            return;
        }
        mod_state = 1;
    }
    base = (BYTE*)GetModuleHandleW(NULL);
    if (!mod_supported(base)) {
        trace_client_state("mod_build_unsupported", 1);
        mod_state = 2;
        return;
    }
    manager = ((mod_manager_fn)(base + 0x3aeb70))();
    if (!manager || !readable_range(manager, sizeof(void*))) {
        if (++mod_attempts >= 600) {
            trace_client_state("mod_manager_timeout", mod_attempts);
            mod_state = 2;
        }
        return;
    }
    /* Never retry partially mounted manifests. The native manager owns each
     * successfully registered database for the rest of this client process. */
    if (GetPrivateProfileStringW(L"levels", L"package1", L"", path, 32768, mod_manifest) &&
        (!readable_range(base + 0x10c44d0, 4) || !*(void**)(base + 0x10c44d0))) {
        if (++mod_attempts >= 3600) {
            trace_client_state("addon_catalog_timeout", 1);
            mod_state = 2;
        }
        return;
    }
    mod_state = 2;
    if (!mount_levels(base, manager, path)) trace_client_state("addon_catalog_failed", 1);
    if (GetPrivateProfileIntW(L"levels", L"only", 0, mod_manifest)) return;
    trace_client_state("mod_png_observer", fang_mod_observe_import(base, mod_manifest));
    fang_mod_install_baseline(base, mod_manifest);
    fang_mod_install_scale(base, mod_manifest);
    fang_mod_install_fit(base, mod_manifest);
    for (index = 1; index <= 8; ++index) {
        if (index >= 7 && GetPrivateProfileIntW(L"mod", L"model_audio", 0, mod_manifest) != 1) continue;
        _snwprintf(key, sizeof(key) / sizeof(wchar_t), L"package%u", index);
        if (!GetPrivateProfileStringW(L"mod", key, L"", path,
            sizeof(path) / sizeof(wchar_t), mod_manifest)) continue;
        if (mod_mount(base, manager, path, -2000 + (int)index, index, NULL, 0)) {
            ++mounted;
            if (index >= 7) ++audio_count;
            trace_client_state("mod_package_mounted", index);
        } else {
            ++failed;
            trace_client_state("mod_package_failed", index);
        }
    }
    trace_client_state("mod_package_count", mounted);
    trace_client_state("mod_package_failure_count", failed);
    trace_client_state("mod_audio_bank_count", audio_count);
    if (mounted && !failed) fang_mod_install_portrait(base, mod_manifest);
    if (mounted && !failed) fang_mod_install_character(base, mod_manifest);
    /* Owned stock heroes use the shipped editor assets. Body editing in Mod
     * mode does not require an import binding or mounted source packages. */
    fang_mod_install_editor(base, mod_manifest);
    if (mounted && !failed && GetPrivateProfileIntW(L"mod", L"editor_scene", 0, mod_manifest) == 1) {
        if (GetPrivateProfileStringW(L"mod", L"package2", L"", path,
            sizeof(path) / sizeof(wchar_t), mod_manifest) &&
            mod_mount(base, manager, path, -1990, 10, NULL, 0)) {
            trace_client_state("mod_editor_scene_package_mounted", 1);
            trace_client_state("mod_editor_environment_package_mounted",
                mod_mount(base, manager, path, -1989, 11, NULL, 0));
            fang_mod_install_scene(base);
        } else trace_client_state("mod_editor_scene_package_failed", 1);
    }
    if (audio_count == 2) {
        if (GetPrivateProfileIntW(L"mod", L"editor_music", 0, mod_manifest) == 1) {
            BYTE music_package[320];
            unsigned int size = fang_mod_music_package(music_package, sizeof(music_package));
            /* path still names package8, the successfully mounted Spore Audio2
             * bank. The additional database contains only a private event. */
            if (size && mod_mount(base, manager, path, -1991, 9, music_package, size)) {
                trace_client_state("mod_editor_music_package_mounted", 1);
                fang_mod_install_music(base, mod_manifest);
            } else trace_client_state("mod_editor_music_package_failed", 1);
        }
        fang_mod_install_audio(base);
        fang_mod_install_emote(base);
        fang_mod_install_dance(base);
    }
}

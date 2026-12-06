#include "scenario/observation.h"

#if FANG_SCENARIO
#include "hook.h"
#include <stdio.h>
#include <string.h>
#include <windows.h>

static volatile LONG observation_sequence;
static volatile LONG scene_load_return_count;
static volatile LONG object_message_construct_count;

// Build103 9D8F50 reads object+716, then combatant+64. Copy only those
// operands at the existing frame observation point; never invoke a getter.
int fang_scenario_actor_health_line(char* line, size_t capacity,
    const void* executable, const void* actor, unsigned int handle,
    unsigned int network_object_id, const char* phase, unsigned long frame) {
    static const BYTE health_layout[] = {0x8B,0x44,0x24,0x04,0x85,0xC0,0x74,0x0E,0x8B,0x80,0xCC,0x02,0x00,0x00,0x85,0xC0,0x74,0x04,0xD9,0x40,0x40,0xC3};
    const BYTE* image = (const BYTE*)executable;
    const BYTE* object = (const BYTE*)actor;
    const BYTE* health;
    unsigned int hit_point_bits = 0;
    int is_hit_point_available = 0;
    int length = 0;
    DWORD last_error = GetLastError();
    if (!image || !line || !phase || !handle ||
        !readable_range(image + 0x5D8F50, sizeof(health_layout)) ||
        memcmp(image + 0x5D8F50, health_layout, sizeof(health_layout)) ||
        !readable_range(object, 720) || *(const unsigned int*)object != handle) goto done;
    health = *(const BYTE* const*)(object + 716);
    if (readable_range(health, 68)) {
        memcpy(&hit_point_bits, health + 64, sizeof(hit_point_bits));
        is_hit_point_available = (hit_point_bits & 0x7F800000u) != 0x7F800000u;
    }
    if (*(const unsigned int*)object != handle ||
        *(const BYTE* const*)(object + 716) != health) goto done;
    length = snprintf(line, capacity,
        "{\"time_ms\":%llu,\"protocol\":\"client_state\","
        "\"kind\":\"scenario_actor_health\",\"client_build\":103,\"phase\":\"%s\","
        "\"frame_sequence\":%lu,\"thread\":%lu,\"object_id\":%u,\"network_object_id\":%u,"
        "\"is_health_component_present\":%s,\"is_hit_point_available\":%s,\"hit_point_bits\":%u}\r\n",
        (unsigned long long)GetTickCount64(), phase, frame,
        (unsigned long)GetCurrentThreadId(), handle, network_object_id,
        health ? "true" : "false", is_hit_point_available ? "true" : "false", hit_point_bits);
    if (length <= 0 || (size_t)length >= capacity) length = 0;
done:
    SetLastError(last_error);
    return length;
}

// Reads: returns Fang's atomic observed object-message construction count.
unsigned long fang_scenario_message_count(void) {
    return (unsigned long)InterlockedCompareExchange(
        &object_message_construct_count, 0, 0);
}

// Modifies: advances Fang observation/load counters and formats a scene-load JSON record into the output buffer.
int fang_scenario_scene_load_line(char* line, size_t capacity,
    unsigned int asset_id, unsigned int load_argument_0, unsigned int load_argument_1,
    unsigned long long time_ms, unsigned long frame, unsigned long thread) {
    unsigned long sequence = (unsigned long)InterlockedIncrement(&observation_sequence);
    unsigned long count = (unsigned long)InterlockedIncrement(&scene_load_return_count);
    return snprintf(line, capacity,
        "{\"time_ms\":%llu,\"protocol\":\"client_state\","
        "\"kind\":\"scenario_scene_load_return\",\"observation_sequence\":%lu,"
        "\"scene_load_return_count\":%lu,\"asset_id\":%u,"
        "\"load_argument_0\":%u,\"load_argument_1\":%u,\"frame_sequence\":%lu,"
        "\"thread\":%lu,\"is_materialization_complete\":null}\r\n",
        time_ms, sequence, count, asset_id, load_argument_0, load_argument_1, frame, thread);
}

// Modifies: advances Fang observation/message counters and formats a message JSON record into the output buffer.
int fang_scenario_message_line(char* line, size_t capacity,
    unsigned int message_id, unsigned long long time_ms,
    unsigned long frame, unsigned long thread) {
    unsigned long sequence = (unsigned long)InterlockedIncrement(&observation_sequence);
    unsigned long count = (unsigned long)InterlockedIncrement(&object_message_construct_count);
    return snprintf(line, capacity,
        "{\"time_ms\":%llu,\"protocol\":\"client_state\","
        "\"kind\":\"scenario_object_message_construct\",\"observation_sequence\":%lu,"
        "\"object_message_construct_count\":%lu,\"message_id\":%u,"
        "\"frame_sequence\":%lu,\"thread\":%lu,\"is_mutation_observed\":null}\r\n",
        time_ms, sequence, count, message_id, frame, thread);
}

// Reads/modifies: samples Fang counters, advances observation sequencing, and formats registry JSON into the output buffer.
int fang_scenario_registry_line(char* line, size_t capacity,
    const char* status, unsigned long long started_time_ms,
    unsigned long long completed_time_ms, unsigned long frame,
    unsigned int object_count, unsigned int unreadable_slot_count,
    unsigned int changed_handle_count, unsigned long started_message_count) {
    unsigned long sequence = (unsigned long)InterlockedIncrement(&observation_sequence);
    return snprintf(line, capacity,
        "{\"time_ms\":%llu,\"protocol\":\"client_state\","
        "\"kind\":\"scenario_registry\",\"frame_sequence\":%lu,"
        "\"registry_status\":\"%s\",\"registry_started_time_ms\":%llu,"
        "\"registry_completed_time_ms\":%llu,\"object_count\":%u,"
        "\"unreadable_slot_count\":%u,\"changed_handle_count\":%u,"
        "\"observation_sequence\":%lu,\"scene_load_return_count\":%lu,"
        "\"started_object_message_count\":%lu,\"completed_object_message_count\":%lu}\r\n",
        completed_time_ms, frame, status, started_time_ms, completed_time_ms,
        object_count, unreadable_slot_count, changed_handle_count, sequence,
        (unsigned long)InterlockedCompareExchange(&scene_load_return_count, 0, 0),
        started_message_count, fang_scenario_message_count());
}
#endif

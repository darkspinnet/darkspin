---Build-103 #233 projectile evidence; completion means collection, never native parity.
---One server/client. Review correlated native object probes and packet traces offline.
local must, check = scenario.Must, scenario.Check

local function pause(ms) check(scenario.Sleep(ms)) end

local function record(label, fields)
    local parts = {"drift_projectile", label, "at_ms=" .. math.floor(scenario.Time())}
    for key, item in pairs(fields or {}) do
        parts[#parts + 1] = key .. "=" .. tostring(item)
    end
    table.sort(parts)
    check(scenario.Log(table.concat(parts, " ")))
end

local function read(client, baseline)
    local world = must(client.World:SnapshotLiving())
    local probe = must(client.World:SnapshotNative())
    local native = probe.gameplay_state
    if world.pid ~= client.PID or world.instance_id ~= client.InstanceID
        or probe.pid ~= client.PID or probe.instance_id ~= client.InstanceID
        or not probe.is_processed or not native or not native.is_available
        or not native.is_world_active or not native.is_rig_ready or not native.position
        or native.frame_sequence == 0 or not world.hero or not world.campaign
        or #world.campaign.members ~= 1 or world.is_npc_truncated then
        error("owned single-player world/native observation unavailable")
    end
    if baseline and (world.user_id ~= baseline.user_id or world.game_id ~= baseline.game_id
        or world.peer_generation ~= baseline.peer_generation
        or world.transport_generation ~= baseline.transport_generation
        or world.zone_generation ~= baseline.zone_generation
        or world.hero.object_id ~= baseline.hero.object_id
        or world.hero.noun ~= baseline.hero.noun
        or native.controlled_handle ~= baseline.controlled_handle) then
        error("projectile trial identity changed; no dependent input")
    end
    return world, native
end

local function capture(client, baseline, label)
    read(client, baseline)
    record("capture_begin", {label = label})
    local report = must(client.Diagnostics:Capture(label))
    record("capture_end", {label = label, manifest = report.manifest_path,
        is_complete = report.is_complete, snapshot_request = report.snapshot and report.snapshot.request,
        state_captured_at = report.snapshot and report.snapshot.state_captured_at,
        outcome = "inconclusive_pending_native_trace_review"})
    read(client, baseline)
end

local function observe(client, baseline, label, durationMS, trackedIDs)
    local deadline = scenario.Time() + durationMS
    local previousFrame = 0
    repeat
        local world, native = read(client, baseline)
        if native.frame_sequence < previousFrame then error("native frame regressed") end
        previousFrame = native.frame_sequence
        record("sample", {phase = label, server_at = world.captured_at,
            frame = native.frame_sequence, hero_id = world.hero.object_id,
            server_x = world.hero.position.x, server_y = world.hero.position.y,
            server_z = world.hero.position.z, native_x = native.position.x,
            native_y = native.position.y, native_z = native.position.z,
            hero_hp = world.hero.hit_point})
        for _, npc in ipairs(world.npcs) do
            if trackedIDs[npc.object_id] or string.lower(npc.noun) == "nomaddrone.noun" then
                record("npc_server_sample", {phase = label, object_id = npc.object_id,
                    noun = npc.noun, x = npc.position.x, y = npc.position.y,
                    z = npc.position.z, hp = npc.hit_point, is_dead = npc.is_dead,
                    is_published = npc.is_published, is_native_proof = false})
            end
        end
        pause(150)
    until scenario.Time() >= deadline
end

local function catalogEntry(client, noun)
    for _, entry in ipairs(must(client.World:NPCCatalog()).entries) do
        if string.lower(entry.noun) == string.lower(noun) then return entry end
    end
end

local function spawn(client, baseline, noun)
    read(client, baseline)
    local entry = catalogEntry(client, noun)
    if not entry or not entry.is_staging_supported then
        record("unsupported_prerequisite", {noun = noun, reason = "exact_controlled_staging_unavailable"})
        return nil
    end
    local npc = must(client.World:SpawnControlledNPC(entry.noun))
    local state = must(npc:Snapshot())
    if not state.is_available or state.is_ai_enabled or state.is_dead
        or state.identity.object_id ~= npc.ObjectID then error("controlled spawn identity/state invalid") end
    record("spawn", {noun = entry.noun, object_id = npc.ObjectID,
        control_generation = state.action_generation})
    return npc
end

local function retire(client, baseline, npc)
    read(client, baseline)
    local state = must(npc:Snapshot())
    if state.is_ai_enabled then must(npc:SetAI(false)) end
    local receipt = must(npc:Retire())
    record("retire", {object_id = npc.ObjectID, request_id = receipt.request_id,
        is_completed = receipt.is_completed})
    if not receipt.is_completed then error("controlled retirement incomplete; no replay") end
end

local function distance(first, second)
    local x, y, z = first.x - second.x, first.y - second.y, first.z - second.z
    return math.sqrt(x * x + y * y + z * z)
end

local function stageHasterTarget(client, baseline, npc)
    local source = must(npc:Snapshot()).position
    local world, native = read(client, baseline)
    local directions = {{-1,0}, {0,-1}, {0,1}, {1,0}, {-0.707,0.707}, {-0.707,-0.707}}
    local destination
    for _, direction in ipairs(directions) do
        local requested = {x = source.x + direction[1] * 18,
            y = source.y + direction[2] * 18, z = source.z}
        local path = must(client.World:Path(native.position, requested))
        if path.is_available and path.is_complete and not path.is_truncated and path.goal
            and distance(path.goal.position, requested) < 0.75
            and distance(source, path.goal.position) >= 16 then
            destination = path.goal.position
            break
        end
    end
    if not destination then
        record("unsupported_prerequisite", {phase = "haster_long_flight",
            reason = "no_complete_mesh_path_to_18m_stationary_target_fixture"})
        return false
    end
    local beforeFrame = native.frame_sequence
    record("haster_target_fixture_begin", {source_id = npc.ObjectID,
        requested_x = destination.x, requested_y = destination.y, requested_z = destination.z,
        server_distance = distance(source, destination), before_frame = beforeFrame})
    local placed = must(client.World:PlaceHero(destination))
    if not placed.is_queued then error("Haster target placement not queued; no replay") end
    local deadline = scenario.Time() + 5000
    repeat
        world, native = read(client, baseline)
        if native.frame_sequence > beforeFrame and distance(native.position, destination) < 0.5
            and world.hero.is_movement_available and world.hero.movement_position
            and distance(world.hero.movement_position, destination) < 0.5 then
            record("haster_target_fixture_arrived", {frame = native.frame_sequence,
                native_x = native.position.x, native_y = native.position.y, native_z = native.position.z,
                source_distance = distance(source, native.position)})
            return true
        end
        pause(100)
    until scenario.Time() >= deadline
    record("haster_target_fixture_unresolved", {native_x = native.position.x,
        native_y = native.position.y, native_z = native.position.z,
        is_server_movement_available = world.hero.is_movement_available,
        server_x = world.hero.movement_position and world.hero.movement_position.x,
        server_y = world.hero.movement_position and world.hero.movement_position.y,
        server_z = world.hero.movement_position and world.hero.movement_position.z})
    error("Haster target fixture lacks independent native arrival; no cast or placement replay")
end

local HasterTrial = {}
HasterTrial.__index = HasterTrial

function HasterTrial:cast()
    local world = read(self.client, self.baseline)
    self.startedAt = scenario.Time()
    record("haster_cast_begin", {trial = 1, object_id = self.npc.ObjectID,
        target_id = world.hero.object_id, ability = "CastZelemHasteBuff",
        expected_continuation = "ZelemHasterAttack"})
    local receipt, castError = self.npc:Cast("CastZelemHasteBuff", world.hero.object_id, 30000)
    record("haster_cast_end", {trial = 1, request_id = receipt and receipt.request_id,
        is_accepted = receipt and receipt.is_accepted, is_settled = receipt and receipt.is_settled,
        failure = castError, is_projectile_observed = false})
    check(castError)
    if not receipt or not receipt.is_accepted or not receipt.is_settled then
        error("Haster ordinary cast did not settle; no replay")
    end
    return nil
end

function HasterTrial:observe()
    local deadline = scenario.Time() + 5000
    while not self.startedAt do
        if scenario.Time() >= deadline then error("Haster cast branch did not begin") end
        pause(25)
    end
    -- The ordinary buff releases into its attack/pursuit producer. This timer
    -- schedules observation only; raw model state decides whether flight was live.
    local remaining = self.startedAt + 1600 - scenario.Time()
    if remaining > 0 then pause(math.ceil(remaining)) end
    capture(self.client, self.baseline, "haster-live-continuation")
    capture(self.client, self.baseline, "haster-continuation-tail")
    return nil
end

local function haster(client, baseline)
    local npc = spawn(client, baseline, "ZelemSpecialHaster_2.noun")
    if not npc then return end
    local state = must(npc:Snapshot())
    local isSupported = false
    for _, name in ipairs(state.supported_ability_names) do
        if name == "CastZelemHasteBuff" then isSupported = true end
    end
    if not isSupported then
        record("unsupported_prerequisite", {noun = "ZelemSpecialHaster_2.noun",
            reason = "authored_haste_continuation_not_admitted"})
        retire(client, baseline, npc)
        return
    end
    -- Ordinary haste admission needs another living ally. A lone Haster
    -- cannot establish its buff-to-projectile continuation.
    local helper = spawn(client, baseline, "ZelemSpecialHaster_2.noun")
    if not helper then
        retire(client, baseline, npc)
        return
    end
    local trackedIDs = {[npc.ObjectID] = true, [helper.ObjectID] = true}
    if not stageHasterTarget(client, baseline, npc) then
        retire(client, baseline, npc)
        retire(client, baseline, helper)
        return
    end
    capture(client, baseline, "haster-before")
    local trial = setmetatable({client = client, baseline = baseline, npc = npc}, HasterTrial)
    local parallelError = scenario.Parallel({
        cast = function() return trial:cast() end,
        observation = function() return trial:observe() end,
    })
    -- Preserve partial command/observer evidence before surfacing either failure.
    capture(client, baseline, "haster-cast-1")
    check(parallelError)
    observe(client, baseline, "haster-flight-1", 2500, trackedIDs)
    capture(client, baseline, "haster-after-1")
    retire(client, baseline, npc)
    retire(client, baseline, helper)
    capture(client, baseline, "haster-retired")
end

local function drone(client, baseline)
    local parent = spawn(client, baseline, "NomadWithDrone_2.noun")
    if not parent then return end
    capture(client, baseline, "drone-parent-before")
    record("drone_ai_begin", {parent_id = parent.ObjectID,
        expected_child_noun = "NomadDrone.Noun", expected_ability = "NomadDroneLaser"})
    must(parent:SetAI(true))
    local trackedIDs = {[parent.ObjectID] = true}
    observe(client, baseline, "drone-stationary-target", 6500, trackedIDs)
    capture(client, baseline, "drone-stationary-target")
    observe(client, baseline, "drone-repeat-flight", 6500, trackedIDs)
    capture(client, baseline, "drone-repeat-flight")
    record("unsupported_prerequisite", {phase = "drone_isolated_cast",
        reason = "owned_child_has_no_controlled_single_cast_handle",
        outcome = "normal_parent_ai_capture_requires_native_birth_laser_review"})
    retire(client, baseline, parent)
    observe(client, baseline, "drone-parent-retired", 2000, trackedIDs)
    capture(client, baseline, "drone-parent-retired")
    local world = read(client, baseline)
    for _, npc in ipairs(world.npcs) do
        if string.lower(npc.noun) == "nomaddrone.noun" and npc.is_published and not npc.is_dead then
            error("owned drone remains after parent retirement; preserve evidence before next phase")
        end
    end
end

local function walkAfflictionOwner(client, baseline, target)
    local world, native = read(client, baseline)
    local targetPosition = must(target:Snapshot()).position
    local x, y = targetPosition.x - native.position.x, targetPosition.y - native.position.y
    local length = math.sqrt(x * x + y * y)
    if length < 0.1 then x, y, length = 1, 0, 1 end
    local destination
    for _, sign in ipairs({1, -1}) do
        local requested = {x = native.position.x - y / length * 5 * sign,
            y = native.position.y + x / length * 5 * sign, z = native.position.z}
        local path = must(client.World:Path(native.position, requested))
        if path.is_available and path.is_complete and not path.is_truncated and path.goal
            and distance(path.goal.position, requested) < 0.5
            and distance(path.goal.position, targetPosition) > 3 then
            local projection = must(client.World:Project(path.goal.position)).projection
            if projection and projection.is_available and projection.is_on_screen then
                destination = path.goal.position
                break
            end
        end
    end
    if not destination then
        record("unsupported_prerequisite", {phase = "affliction_owner_walk",
            reason = "no_reachable_on_screen_lateral_ground_point"})
        return false
    end
    local beforePosition, beforeFrame = native.position, native.frame_sequence
    record("affliction_owner_walk_begin", {object_id = world.hero.object_id,
        native_handle = native.controlled_handle, frame = beforeFrame,
        requested_x = destination.x, requested_y = destination.y, requested_z = destination.z})
    local receipt = must(client.World:Click(destination))
    local click = receipt.gameplay_click
    if not receipt.is_processed or not click or not click.is_press_poll_observed
        or not click.is_release_poll_observed then
        error("Affliction owner ground input lacks paired polls; no replay")
    end
    record("affliction_owner_walk_input", {retained_handle = click.retained_handle,
        is_ground_query_success = click.is_native_ground_query_success,
        chosen_x = click.chosen_ground_point and click.chosen_ground_point.x,
        chosen_y = click.chosen_ground_point and click.chosen_ground_point.y,
        chosen_z = click.chosen_ground_point and click.chosen_ground_point.z})
    capture(client, baseline, "affliction-owner-moving")
    local deadline = scenario.Time() + 2500
    repeat
        world, native = read(client, baseline)
        local displacement = distance(native.position, beforePosition)
        if native.frame_sequence > beforeFrame and displacement >= 1 then
            record("affliction_owner_walk_observed", {object_id = world.hero.object_id,
                native_handle = native.controlled_handle, frame = native.frame_sequence,
                displacement = displacement, native_x = native.position.x,
                native_y = native.position.y, native_z = native.position.z,
                server_x = world.hero.position.x, server_y = world.hero.position.y,
                server_z = world.hero.position.z})
            return true
        end
        pause(100)
    until scenario.Time() >= deadline
    record("unsupported_prerequisite", {phase = "affliction_owner_walk",
        reason = "paired_native_input_did_not_yield_observed_owner_displacement",
        outcome = "inconclusive_no_replay"})
    return false
end

local function affliction(client, baseline)
    local target = spawn(client, baseline, "ZelemBasicHybrid_2.Noun")
    if not target then return end
    local state = must(target:Snapshot())
    local aim = {x = state.position.x, y = state.position.y, z = state.position.z + 1.5}
    local window = must(client.UI:InspectWindow()).window
    local projection = must(client.World:Project(aim)).projection
    if not window or window.width ~= 1280 or window.height ~= 720
        or not projection or not projection.is_available or not projection.is_on_screen then
        record("unsupported_prerequisite", {phase = "affliction", reason = "verified_native_hotbar_aim_unavailable"})
        retire(client, baseline, target)
        return
    end
    capture(client, baseline, "affliction-before")
    local world = read(client, baseline)
    local previousRevision = world.ability and world.ability.last_dispatch
        and world.ability.last_dispatch.revision or 0
    record("affliction_input_begin", {target_id = target.ObjectID, ability_id = 4071514749,
        hero_noun = world.hero.noun, previous_revision = previousRevision})
    local button = must(client.UI:Click(605, 655))
    if not button.is_processed then error("random hotbar edge unprocessed; no replay") end
    pause(300)
    read(client, baseline)
    local receipt = must(client.World:Click(aim))
    local click = receipt.gameplay_click
    if not receipt.is_processed or not click or not click.is_press_poll_observed
        or not click.is_release_poll_observed then error("Affliction input lacked paired polls; no replay") end
    record("affliction_input_end", {retained_handle = click.retained_handle,
        is_cast_observed = false})
    local deadline = scenario.Time() + 5000
    local isDispatchObserved = false
    repeat
        local current = read(client, baseline)
        local dispatch = current.ability and current.ability.last_dispatch
        if dispatch and dispatch.revision > previousRevision then
            record("affliction_dispatch", {revision = dispatch.revision,
                asset = dispatch.ability_asset, ability_id = dispatch.ability_id})
            if dispatch.revision ~= previousRevision + 1
                or dispatch.actor_object_id ~= baseline.hero.object_id
                or dispatch.ability_id ~= 4071514749 or dispatch.slot ~= "random"
                or dispatch.ability_asset ~= "AfflictionBolt" then
                error("unexpected random dispatch identity; no replay")
            end
            isDispatchObserved = true
            break
        end
        pause(100)
    until scenario.Time() >= deadline
    if not isDispatchObserved then error("Affliction dispatch unobserved after native input; no replay") end
    local trackedIDs = {[target.ObjectID] = true}
    capture(client, baseline, "affliction-initial-flight")
    local isOwnerWalkObserved = walkAfflictionOwner(client, baseline, target)
    observe(client, baseline, "affliction-target-contact-owner-fallback", 1500, trackedIDs)
    capture(client, baseline, "affliction-owner-fallback-window")
    -- A second ordinary eligible enemy supplies a replacement candidate. The
    -- projectile's actual selected target must be recovered from captured traces.
    local replacement = spawn(client, baseline, "ZelemBasicHybrid_2.Noun")
    if replacement then trackedIDs[replacement.ObjectID] = true end
    observe(client, baseline, "affliction-replacement-window", 1500, trackedIDs)
    capture(client, baseline, "affliction-replacement-window")
    observe(client, baseline, "affliction-retirement-window", 8500, trackedIDs)
    capture(client, baseline, "affliction-retirement-window")
    record("affliction_outcome", {outcome = "inconclusive_pending_native_trace_review",
        is_target_transition_proven = false, is_owner_walk_observed = isOwnerWalkObserved,
        reason = "server_dispatch_is_not_native_trajectory_proof"})
    return isOwnerWalkObserved
end

local function collect(client, baseline)
    haster(client, baseline)
    drone(client, baseline)
    local isOwnerWalkObserved = affliction(client, baseline) or false
    capture(client, baseline, "projectile-collection-complete")
    record("collection_complete", {outcome = "inconclusive_pending_native_trace_review",
        is_native_parity_proven = false, is_owner_walk_observed = isOwnerWalkObserved,
        is_moving_target_phase_covered = false})
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name = "drift-projectile",
        hero_nouns = {753829266, 1667741389, 576185321}, chain_progression = 1}))
    local client = must(profile:Launch({client_id = "drift-projectile", launch_mode = "normal",
        screen_width = 1280, screen_height = 720, native_ui_scale_percent = 100,
        is_intro_skipped = true}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed = 104729, is_ambient_population_suppressed = true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    must(client.World:Ready())
    local baseline, native = read(client)
    baseline.controlled_handle = native.controlled_handle
    if baseline.hero.noun ~= 753829266 then error("Wraith Gamma prerequisite unavailable") end
    record("identity", {pid = client.PID, instance = client.InstanceID,
        game_id = baseline.game_id, zone_generation = baseline.zone_generation,
        peer_generation = baseline.peer_generation, transport_generation = baseline.transport_generation,
        hero_id = baseline.hero.object_id, native_handle = native.controlled_handle,
        client_build = 103, run_seed = 104729})
    must(client.World:RestoreHero({maximum_hit_point = 1000000, hit_point = 1000000}))
    local isCollected, failure = pcall(collect, client, baseline)
    if not isCollected then
        -- Capture without dependent gameplay or baseline assertions so partial
        -- evidence survives an epoch change or rejected command.
        local report, captureError = client.Diagnostics:Capture("projectile-collection-failed")
        record("collection_failed", {failure = tostring(failure),
            manifest = report and report.manifest_path or tostring(captureError),
            outcome = "inconclusive"})
        error(failure)
    end
end

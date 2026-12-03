---Build-103 Invincitron evidence: natural child birth, native targeting, owner combat death.
---Collection never equates server orbit/HP or input processing with native behavior.
local must, check = scenario.Must, scenario.Check
local Trial = {}
Trial.__index = Trial

local function find(world, objectID)
    for _, npc in ipairs(world.npcs) do
        if npc.object_id == objectID then return npc end
    end
end

function Trial:log(label, fields)
    local parts = {"INVINCITRON", label, "t_ms=" .. math.floor(scenario.Time())}
    for name, item in pairs(fields or {}) do parts[#parts+1] = name .. "=" .. tostring(item) end
    table.sort(parts)
    check(scenario.Log(table.concat(parts, " ")))
end

function Trial:read()
    local world = must(self.client.World:SnapshotLiving())
    local probe = must(self.client.World:SnapshotNative())
    local native, pin = probe.gameplay_state, self.pin
    if world.pid ~= self.client.PID or world.instance_id ~= self.client.InstanceID
        or probe.pid ~= self.client.PID or probe.instance_id ~= self.client.InstanceID
        or not probe.is_processed or not native or not native.is_available
        or not native.is_world_active or not native.is_rig_ready or not native.position
        or native.frame_sequence == 0 or world.is_npc_truncated or not world.hero
        or not world.campaign or #world.campaign.members ~= 1 then
        error("owned single-player world/native observation unavailable; no dependent input")
    end
    if pin and (world.user_id ~= pin.user_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation
        or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation
        or world.hero.object_id ~= pin.hero.object_id or world.hero.noun ~= pin.hero.noun
        or native.controlled_handle ~= pin.controlled_handle) then
        error("Invincitron trial identity changed; no replay")
    end
    if self.frame and native.frame_sequence < self.frame then error("native frame regressed") end
    if self.frame ~= native.frame_sequence then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time() - self.frame_at > 2000 then error("native frame stopped advancing") end
    for _, identity in ipairs({{self.parent_id, "nomadwithdrone_2.noun"},
        {self.child_id, "nomaddrone.noun"}}) do
        local npc = identity[1] and find(world, identity[1])
        if npc and npc.noun:lower() ~= identity[2] then error("tracked NPC ID was reused") end
    end
    return world, native
end

function Trial:sample(label)
    local world, native = self:read()
    self:log(label, {server_at=world.captured_at, frame=native.frame_sequence,
        hero_id=world.hero.object_id, hero_hp=world.hero.hit_point,
        native_hero_x=native.position.x, native_hero_y=native.position.y,
        native_hero_z=native.position.z})
    for _, objectID in ipairs({self.parent_id, self.child_id}) do
        local npc = find(world, objectID)
        self:log("server_npc", {phase=label, id=objectID, noun=npc and npc.noun,
            x=npc and npc.position.x, y=npc and npc.position.y, z=npc and npc.position.z,
            hp=npc and npc.hit_point, is_dead=npc and npc.is_dead,
            is_published=npc and npc.is_published, is_native_proof=false})
    end
    return world
end

function Trial:capture(label)
    self:read()
    local report = must(self.client.Diagnostics:Capture("invincitron-" .. label))
    self:log("capture", {phase=label, manifest=report.manifest_path,
        is_complete=report.is_complete, request=report.snapshot and report.snapshot.request})
    self:read()
end

function Trial:observe(label, duration)
    local deadline = scenario.Time() + duration
    repeat
        self:sample(label)
        check(scenario.Sleep(150))
    until scenario.Time() >= deadline
end

function Trial:spawn()
    local before = self:read()
    local oldIDs = {}
    for _, npc in ipairs(before.npcs) do oldIDs[npc.object_id] = true end
    -- Ordinary parent admission starts its existing AI and creates its own drone.
    -- Never manufacture an owned child or use a controlled retirement/death shortcut.
    local receipt = must(self.client.World:Spawn("NomadWithDrone_2.Noun"))
    self.parent_id = receipt.object_id
    if not receipt.is_published or self.parent_id == 0 or receipt.game_id ~= self.pin.game_id
        or receipt.peer_generation ~= self.pin.peer_generation
        or receipt.transport_generation ~= self.pin.transport_generation
        or receipt.zone_generation ~= self.pin.zone_generation then
        error("normal parent admission lacks correlated publication")
    end
    self:log("normal_parent_birth", {id=self.parent_id, request=receipt.request_id,
        is_ai_enabled=receipt.is_ai_enabled, is_controlled_retirement_used=false})
    local deadline = scenario.Time() + 10000
    repeat
        local world = self:read()
        local parent = find(world, self.parent_id)
        if not parent or parent.is_dead then error("parent disappeared/died before child birth") end
        for _, npc in ipairs(world.npcs) do
            if not oldIDs[npc.object_id] and npc.noun:lower() == "nomaddrone.noun"
                and npc.is_published and not npc.is_dead then
                if self.child_id and self.child_id ~= npc.object_id then
                    error("multiple new drones; unique child candidate is unavailable")
                end
                self.child_id = npc.object_id
            end
        end
        if self.child_id then break end
        check(scenario.Sleep(100))
    until scenario.Time() >= deadline
    if not self.child_id then error("natural parent-created drone was not observed within10s") end
    self:log("child_candidate", {id=self.child_id, expected_owner=self.parent_id,
        ownership_proof="raw_server_state_and_native_birth_required",
        typed_world_owner_field_available=false})
    self:capture("natural-child-birth")
end

function Trial:basic(objectID, label)
    local world = self:read()
    local npc = find(world, objectID)
    if not npc or npc.is_dead or not npc.is_published then return false end
    local previous = world.ability.last_dispatch and world.ability.last_dispatch.revision or 0
    local aim = {x=npc.position.x, y=npc.position.y, z=npc.position.z+0.3}
    self:log("native_basic_begin", {phase=label, intended_id=objectID,
        before_hp=npc.hit_point, previous_revision=previous,
        aim_x=aim.x, aim_y=aim.y, aim_z=aim.z})
    local receipt = must(self.client.World:Hold(aim, 150))
    local click = receipt.gameplay_click
    if not receipt.is_processed or not click or not click.is_press_poll_observed
        or not click.is_release_poll_observed then
        error("native hold receipt incomplete; no replay")
    end
    self:log("native_basic_input", {phase=label, intended_id=objectID,
        retained_native_handle=click.retained_handle,
        is_ground_query_success=click.is_native_ground_query_success})
    local deadline = scenario.Time()+2500
    repeat
        world = self:read()
        local dispatch = world.ability.last_dispatch
        if dispatch and dispatch.revision > previous then
            self:log("native_basic_dispatch", {phase=label, intended_id=objectID,
                revision=dispatch.revision, actor=dispatch.actor_object_id,
                actual_target=dispatch.target_object_id, slot=dispatch.slot,
                asset=dispatch.ability_asset, ability_id=dispatch.ability_id})
            if dispatch.actor_object_id ~= self.pin.hero.object_id or dispatch.slot ~= "basic"
                or dispatch.ability_asset ~= "LightningRogueBasic" or dispatch.ability_id ~= 75786000 then
                error("unexpected native basic dispatch identity; no replay")
            end
            return dispatch.target_object_id == objectID
        end
        check(scenario.Sleep(100))
    until scenario.Time() >= deadline
    self:log("unsupported_prerequisite", {phase=label, intended_id=objectID,
        reason="no_fresh_semantic_basic_target_dispatch_after_single_native_hold"})
    return false
end

function Trial:collect()
    self:spawn()
    self:observe("alive-orbit-first", 6500)
    self:capture("alive-orbit-first")
    self:observe("alive-orbit-second", 6500)
    self:capture("alive-orbit-second")
    local world = self:read()
    local child = find(world, self.child_id)
    local initialHP = child and child.hit_point
    for attempt = 1, 3 do
        world = self:read()
        local parent = find(world, self.parent_id)
        if not parent or parent.is_dead then break end
        local isChildTargeted = self:basic(self.child_id, "child-" .. attempt)
        self:observe("child-basic-window-" .. attempt, 1200)
        self:capture("child-basic-" .. attempt)
        world = self:read()
        child = find(world, self.child_id)
        self:log("child_damage_observation", {attempt=attempt,
            is_exact_basic_target_observed=isChildTargeted, before_hp=initialHP,
            after_hp=child and child.hit_point, is_dead=child and child.is_dead,
            outcome="native_target_and_damage_trace_review_required"})
        if not isChildTargeted then
            self:log("unsupported_prerequisite", {phase="direct-drone-damage",
                reason="native_basic_did_not_select_exact_untargetable_child",
                is_invulnerability_proven=false})
            break
        end
    end
    self:capture("before-parent-combat")
    local isParentDead = false
    for attack = 1, 32 do
        world = self:read()
        local parent = find(world, self.parent_id)
        if parent and parent.is_dead then isParentDead = true; break end
        if not parent or not parent.is_published then
            error("parent disappeared without observed combat death")
        end
        local isTargeted = self:basic(self.parent_id, "parent-" .. attack)
        self:observe("parent-basic-window-" .. attack, 1200)
        if not isTargeted then
            self:capture("parent-basic-unconfirmed")
            self:log("PARTIAL_COLLECTION", {reason="parent_native_basic_target_unconfirmed",
                is_owner_combat_death_proven=false})
            return
        end
    end
    world = self:read()
    local parent = find(world, self.parent_id)
    isParentDead = isParentDead or (parent ~= nil and parent.is_dead)
    self:capture("parent-combat-death-window")
    if not isParentDead then
        self:log("PARTIAL_COLLECTION", {reason="parent_survived_bounded_native_basics",
            is_owner_combat_death_proven=false})
        return
    end
    self:log("parent_combat_death_observed", {parent_id=self.parent_id,
        child_id=self.child_id, is_forced_defeat_used=false,
        child_death_requires_independent_native_trace=true})
    self:observe("owner-dead-child-lifecycle", 8000)
    self:capture("owner-dead-child-settled")
    self:log("COLLECTION_COMPLETE", {is_native_orbit_parity_proven=false,
        reason="review_birth_owner_native_trajectory_target_damage_and_deletion_traces"})
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-invincitron",
        hero_nouns={454054015,3618328019,749013658}, chain_progression=1}))
    local client = must(profile:Launch({client_id="drift-invincitron", launch_mode="normal",
        screen_width=1280, screen_height=720, native_ui_scale_percent=100, is_intro_skipped=true}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729, is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    must(client.World:Ready())
    local trial = setmetatable({client=client}, Trial)
    local world, native = trial:read()
    if world.hero.noun ~= 454054015 then error("Blitz Beta prerequisite unavailable") end
    world.controlled_handle = native.controlled_handle
    trial.pin = world
    trial:log("identity", {pid=client.PID, instance=client.InstanceID, user=world.user_id,
        game=world.game_id, peer=world.peer_generation, transport=world.transport_generation,
        zone=world.zone_generation, hero=world.hero.object_id, handle=native.controlled_handle,
        client_build=103, seed=104729})
    -- Durable living victim fixture only; damage, targetability and cooldowns are ordinary.
    must(client.World:RestoreHero({maximum_hit_point=1000000, hit_point=1000000}))
    local isCollected, failure = pcall(Trial.collect, trial)
    if not isCollected then
        local report, captureError = client.Diagnostics:Capture("invincitron-failure")
        trial:log("collection_failed", {reason=tostring(failure),
            manifest=report and report.manifest_path or tostring(captureError)})
        error(failure)
    end
end

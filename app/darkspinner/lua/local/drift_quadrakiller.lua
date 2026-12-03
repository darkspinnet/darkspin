---Build103 Quadrakiller: ordinary birth, native combat death, corpse input and living control.
---Retained target bookkeeping alone is not a death-state defect. Review raw HP/packets/handles.
local must, check = scenario.Must, scenario.Check
local Trial = {}
Trial.__index = Trial
local heroNoun, basicID = 454054015, 75786000

local function find(world, objectID)
    for _, npc in ipairs(world.npcs) do
        if npc.object_id == objectID then return npc end
    end
end

function Trial:log(label, fields)
    local parts = {"QUADRAKILLER", label, "t_ms=" .. math.floor(scenario.Time())}
    for name, item in pairs(fields or {}) do parts[#parts+1] = name .. "=" .. tostring(item) end
    table.sort(parts)
    check(scenario.Log(table.concat(parts, " ")))
end

function Trial:read(isInitial)
    local world = must(self.client.World:SnapshotLiving())
    local probe = must(self.client.World:SnapshotNative())
    local native, pin = probe.gameplay_state, self.pin
    if world.pid ~= self.client.PID or world.instance_id ~= self.client.InstanceID
        or probe.pid ~= self.client.PID or probe.instance_id ~= self.client.InstanceID
        or not probe.is_processed or not world.hero
        or world.hero.noun ~= heroNoun or not world.campaign or #world.campaign.members ~= 1 then
        self:log("identity_guard_failed", {world_pid=world.pid,expected_pid=self.client.PID,
            world_instance=world.instance_id,expected_instance=self.client.InstanceID,
            probe_pid=probe.pid,probe_instance=probe.instance_id,is_processed=probe.is_processed,
            hero_noun=world.hero and world.hero.noun,
            member_count=world.campaign and #world.campaign.members,
            is_npc_truncated=world.is_npc_truncated})
        error("owned single-player identity observation unavailable")
    end
    if not native or not native.is_available or not native.is_world_active
        or not native.is_rig_ready or not native.position or native.frame_sequence == 0 then
        self:log("native_readiness", {is_available=native and native.is_available,
            is_world_active=native and native.is_world_active,is_rig_ready=native and native.is_rig_ready,
            is_position_present=native and native.position ~= nil,frame=native and native.frame_sequence,
            is_initial=isInitial})
        if isInitial and (not native or not native.is_world_active or not native.is_rig_ready
            or not native.position) then return nil end
        error("native gameplay observation unavailable")
    end
    if pin and (world.user_id ~= pin.user_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation
        or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation
        or world.hero.object_id ~= pin.hero.object_id or world.hero.noun ~= pin.hero.noun
        or native.controlled_handle ~= pin.controlled_handle) then
        error("Quadrakiller trial identity changed; no replay")
    end
    if self.frame and native.frame_sequence < self.frame then error("native frame regressed") end
    if self.frame ~= native.frame_sequence then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time() - self.frame_at > 2000 then error("native frame stopped advancing") end
    if world.hero.hit_point <= 0 then error("hero died; dependent input unsupported") end
    for _, identity in ipairs(self.identities or {}) do
        local npc = find(world, identity.id)
        if not npc and world.is_npc_truncated then
            error("tracked actor absent from truncated NPC list; absence inconclusive: " .. identity.id)
        end
        if npc and npc.noun:lower() ~= identity.noun then error("tracked object ID reused") end
    end
    if world.is_npc_truncated and not self.has_logged_truncation then
        self.has_logged_truncation=true
        self:log("bounded_npc_list", {total=world.npc_total,is_truncated=true,
            reason="all_tracked_IDs_present_untracked_absence_inconclusive"})
    end
    return world, native
end

function Trial:capture(label)
    self:read()
    local report = must(self.client.Diagnostics:Capture("quadra-" .. label))
    self:log("capture", {phase=label, manifest=report.manifest_path,
        request=report.snapshot and report.snapshot.request, is_complete=report.is_complete})
    if not report.snapshot or not report.snapshot.is_complete then error("raw capture incomplete") end
    self:read()
end

function Trial:sample(label)
    local world, native = self:read()
    self:log(label, {server_at=world.captured_at, frame=native.frame_sequence,
        hero=world.hero.object_id, handle=native.controlled_handle, hero_hp=world.hero.hit_point,
        native_x=native.position.x, native_y=native.position.y, native_z=native.position.z})
    for _, identity in ipairs(self.identities) do
        local npc = find(world, identity.id)
        self:log("server_npc", {phase=label, id=identity.id, noun=identity.noun,
            hp=npc and npc.hit_point, is_dead=npc and npc.is_dead,
            x=npc and npc.position.x, y=npc and npc.position.y, z=npc and npc.position.z,
            is_published=npc and npc.is_published, is_native_hp_proof=false})
    end
    return world
end

function Trial:waitGate(deathTargetID)
    local deadline = scenario.Time()+10000
    repeat
        local world, native = self:read()
        local deathTarget = deathTargetID and find(world, deathTargetID)
        if deathTarget and deathTarget.is_dead then
            self:corpse(deathTarget)
            return world, true
        end
        local gate = native.input_gate
        if gate and gate.is_available and gate.controlled_handle == native.controlled_handle
            and gate.frame_sequence == native.frame_sequence and gate.owner_thread_id == native.owner_thread_id
            and gate.is_client_attribute_cache and gate.hit_point and gate.hit_point > 0
            and gate.immobilized and gate.immobilized <= 0 and gate.rooted and gate.rooted <= 0
            and gate.active_definition == 0 and gate.response_definition == 0
            and gate.queued_definition == 0 and gate.pending_movement_active == 0 then
            return world
        end
        check(scenario.Sleep(100))
    until scenario.Time() >= deadline
    error("native input prerequisites not clear; no edge submitted")
end

function Trial:spawn(noun)
    self:read()
    local receipt = must(self.client.World:Spawn(noun))
    if not receipt.is_published or not receipt.is_ai_enabled or receipt.object_id == 0
        or receipt.game_id ~= self.pin.game_id or receipt.peer_generation ~= self.pin.peer_generation
        or receipt.transport_generation ~= self.pin.transport_generation
        or receipt.zone_generation ~= self.pin.zone_generation then
        error("ordinary NPC publication/identity unavailable")
    end
    self.identities[#self.identities+1] = {id=receipt.object_id, noun=noun:lower()}
    self:log("ordinary_birth", {id=receipt.object_id, noun=noun, request=receipt.request_id})
    local npc = find(self:read(), receipt.object_id)
    if not npc or npc.is_dead or npc.is_fixture then error("living ordinary NPC unavailable") end
    return receipt.object_id
end

function Trial:hold(point, label)
    local receipt = must(self.client.World:Hold(point, 150))
    local click = receipt.gameplay_click
    if not receipt.is_processed or not click or not click.is_press_poll_observed
        or not click.is_release_poll_observed then error("native hold incomplete; no replay") end
    self:log("native_hold", {phase=label, retained_handle=click.retained_handle,
        is_ground_query_success=click.is_native_ground_query_success,
        point_x=point.x, point_y=point.y, point_z=point.z,
        retained_handle_is_bug_proof=false})
    return click
end

function Trial:corpse(npc)
    -- This ONE input precedes diagnostics, sleeps and all other post-death actions.
    -- The point uses the last authoritative corpse root; raw native ray/handle evidence
    -- determines whether it actually selected the corpse. Never force a retained target.
    self.death_observed_at = scenario.Time()
    self:hold({x=npc.position.x,y=npc.position.y,z=npc.position.z+0.3}, "corpse-once")
    self:log("combat_death_observed", {id=npc.object_id, hp=npc.hit_point,
        death_observed_at=self.death_observed_at, is_forced_death_used=false})
    self:capture("death-window")
    local deadline = scenario.Time()+3000
    repeat
        self:sample("corpse-settling")
        check(scenario.Sleep(100))
    until scenario.Time() >= deadline
    self:capture("death-settled")
end

function Trial:basic(objectID, label, isDeathMonitored)
    local world, isAlreadyDead = self:waitGate(isDeathMonitored and objectID)
    if isAlreadyDead then return true end
    local npc = find(world, objectID)
    if not npc or npc.is_dead or not npc.is_published then error("living basic target unavailable") end
    local previous = world.ability.last_dispatch and world.ability.last_dispatch.revision or 0
    local beforeHP, lastRevision = npc.hit_point, previous
    self:log("basic_begin", {phase=label, id=objectID, hp=npc.hit_point, revision=previous})
    self:hold({x=npc.position.x,y=npc.position.y,z=npc.position.z+0.3}, label)
    local deadline, isDispatched = scenario.Time()+2500, false
    local isExactRawTarget, isHPProgress = false, false
    repeat
        world = self:read()
        npc = find(world, objectID)
        local dispatch = world.ability.last_dispatch
        if dispatch and dispatch.revision > previous then
            if dispatch.revision < lastRevision then error("basic dispatch revision regressed") end
            if dispatch.revision ~= lastRevision then
                self:log("native_basic_dispatch", {phase=label, intended_id=objectID,
                    revision=dispatch.revision, previous_revision=lastRevision, actor=dispatch.actor_object_id,
                    raw_target=dispatch.target_object_id,slot=dispatch.slot,asset=dispatch.ability_asset,
                    ability=dispatch.ability_id,at=dispatch.at,
                    is_raw_target_unresolved=dispatch.target_object_id == 0})
            end
            lastRevision=dispatch.revision
            -- Ordinary native pursuit can produce several accepted commands per hold.
            -- Raw target0 is resolved later by basic admission; it is not hit evidence.
            if dispatch.actor_object_id ~= self.pin.hero.object_id
                or dispatch.slot ~= "basic" or dispatch.ability_asset ~= "LightningRogueBasic"
                or dispatch.ability_id ~= basicID
                or (dispatch.target_object_id ~= objectID and dispatch.target_object_id ~= 0) then
                error("unexpected basic dispatch; no replay")
            end
            isExactRawTarget=isExactRawTarget or dispatch.target_object_id == objectID
            isDispatched = true
        end
        if not npc then error("target disappeared without observed death") end
        isHPProgress=isHPProgress or npc.hit_point < beforeHP
        if isDeathMonitored and npc.is_dead then
            self:corpse(npc)
            return true
        end
        self:log("basic_hp", {phase=label, id=objectID, hp=npc.hit_point, is_dead=npc.is_dead})
        check(scenario.Sleep(50))
    until scenario.Time() >= deadline
    if not isDispatched then error("no exact fresh basic dispatch; no replay") end
    self:log("basic_target_observation", {phase=label,id=objectID,before_hp=beforeHP,after_hp=npc.hit_point,
        is_exact_raw_target=isExactRawTarget,is_hp_progress=isHPProgress,
        is_native_hit_proven=false})
    if not isExactRawTarget and not isHPProgress then
        error("raw target0 unresolved without bounded target HP progress; no replay")
    end
    return false
end

function Trial:collect()
    self:capture("before-birth")
    self.quadra_id = self:spawn("CryosSpecialOne_2.Noun")
    local deadline = scenario.Time()+4000
    repeat
        local world = self:sample("alive-ordinary-ai")
        local npc = find(world, self.quadra_id)
        if not npc or npc.is_dead then error("Quadrakiller died before native combat") end
        check(scenario.Sleep(100))
    until scenario.Time() >= deadline
    self:capture("alive-before-combat")
    local isDead = false
    for attack = 1,40 do
        if self:basic(self.quadra_id, "kill-" .. attack, true) then isDead=true; break end
    end
    if not isDead then error("Quadrakiller survived40 bounded native holds; no forced finish") end
    -- Ordinary living target after corpse input separates corpse bookkeeping from input failure.
    local controlID = self:spawn("CitadelBasicGunner.Noun")
    self:capture("living-control-before")
    self:basic(controlID, "living-control-once", false)
    self:capture("living-control-after")
    self:log("COLLECTION_COMPLETE", {is_death_state_bug_proven=false,
        reason="review_native_HP_death_receipt_targetability_corpse_and_living_control"})
end

function Trial:run()
    local world,native
    local deadline=scenario.Time()+10000
    repeat
        world,native=self:read(true)
        if world then break end
        check(scenario.Sleep(100))
    until scenario.Time() >= deadline
    if not world then error("initial native rig readiness unavailable within10s") end
    world.controlled_handle=native.controlled_handle; self.pin=world
    local catalog=must(self.client.World:NPCCatalog())
    local mission=must(self.client.Mission:SnapshotMission()).state
    if catalog.level:lower() ~= "cryos_3" or mission.is_replay or mission.is_replay_randomized then
        error("fresh first-tier Cryos3 prerequisite unavailable")
    end
    self:log("identity", {pid=self.client.PID,instance=self.client.InstanceID,game=world.game_id,
        user=world.user_id,peer=world.peer_generation,transport=world.transport_generation,
        zone=world.zone_generation,hero=world.hero.object_id,handle=native.controlled_handle,
        client_build=103,mission=10,level=catalog.level,is_original_report_layout_proven=false,
        original_report="randomized_replay_9-4_cryos2_difficulty36_seed0x1f899b4b5d566c38"})
    must(self.client.World:RestoreHero({maximum_hit_point=1000000,hit_point=1000000}))
    self:collect()
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-quadrakiller",
        hero_nouns={heroNoun,2530835539,2564618664},chain_progression=9}))
    local client = must(profile:Launch({client_id="drift-quadrakiller",launch_mode="normal",
        screen_width=1280,screen_height=720,native_ui_scale_percent=100,is_intro_skipped=true}))
    must(client:Login()); must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation)); must(client.Mission:Enter(10)); must(client.World:Ready())
    local trial = setmetatable({client=client,identities={}},Trial)
    local isCollected,failure=pcall(Trial.run,trial)
    if not isCollected then
        local report,captureError=client.Diagnostics:Capture("quadra-failure")
        trial:log("collection_failed", {reason=tostring(failure),
            manifest=report and report.manifest_path or tostring(captureError)})
        error(failure)
    end
end

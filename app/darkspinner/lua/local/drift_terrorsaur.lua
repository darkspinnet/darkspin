---Observe Terrorsaur ordinary first aggro, introduction and SpreadShot delivery.
---#195 terrosaur-wasnt-attacking...20261108T030131: fresh Cryos3 admission, not original actor238 placement.
local must, check = scenario.Must, scenario.Check
local Trial = {}
Trial.__index = Trial
local noun = "CryosSpecialTwo.Noun"

local function point(position)
    if position == nil then return "unavailable" end
    return string.format("%.5f,%.5f,%.5f", position.x, position.y, position.z)
end

local function actor(world, objectID)
    for _, npc in ipairs(world.npcs) do
        if npc.object_id == objectID then return npc end
    end
end

function Trial:log(message)
    check(scenario.Log(string.format("TERRORSAUR_DRIFT t=%.3f since_receipt=%.3f object=%d %s",
        scenario.Time(), self.born_at and scenario.Time()-self.born_at or 0, self.object_id or 0, message)))
end

function Trial:sample()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local receipt = must(self.client.World:SnapshotNative())
    local native, pin = receipt.gameplay_state, self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.user_id ~= pin.user_id
        or world.pid ~= pin.pid or world.instance_id ~= pin.instance_id
        or world.game_id ~= pin.game_id or world.peer_generation ~= pin.peer_generation
        or world.transport_generation ~= pin.transport_generation or world.zone_generation ~= pin.zone_generation
        or world.hero.object_id ~= pin.hero_id or world.hero.noun ~= pin.hero_noun
        or not receipt.is_processed or receipt.pid ~= pin.pid or receipt.instance_id ~= pin.instance_id
        or native == nil or not native.is_available or not native.is_world_active or native.position == nil
        or native.controlled_handle ~= pin.controlled_handle then
        error("owned process/world/hero or native observation changed; no replay")
    end
    if self.frame ~= nil and native.frame_sequence < self.frame then error("native frame moved backward") end
    if self.frame ~= native.frame_sequence then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time()-self.frame_at > 1500 then error("native gameplay frame stopped advancing") end
    local npc = actor(world, self.object_id)
    if npc == nil and world.is_npc_truncated then
        error("exact Terrorsaur absent from bounded NPC observation; absence is inconclusive")
    end
    if npc == nil or npc.noun:lower() ~= noun:lower() or npc.is_dead or not npc.is_published then
        error("ordinary Terrorsaur disappeared, changed identity or died during the Terrorsaur observation")
    end
    if world.is_npc_truncated and not self.has_logged_truncation then
        self.has_logged_truncation = true
        self:log("NPC list truncated; exact owned spawn is present and guarded, other actor absence is inconclusive")
    end
    self.has_damage = self.has_damage or world.hero.hit_point < self.initial_hp
    if self.previous_position ~= nil and (npc.position.x ~= self.previous_position.x
        or npc.position.y ~= self.previous_position.y or npc.position.z ~= self.previous_position.z) then
        self.has_server_motion = true
    end
    self.previous_position = npc.position
    self:log(string.format("server_at=%s frame=%d native_tick=%d hero_server=%s hero_native=%s npc_server=%s npc_hp=%.4f hero_hp=%.4f server_motion=%s hero_damage=%s",
        world.captured_at, native.frame_sequence, receipt.completed_tick_ms,
        point(world.hero.position), point(native.position), point(npc.position), npc.hit_point,
        world.hero.hit_point, tostring(self.has_server_motion), tostring(self.has_damage)))
    return nil
end

function Trial:observe()
    local deadline = self.born_at+20000
    repeat
        self:sample()
        check(scenario.Sleep(75))
    until scenario.Time() >= deadline
    return nil
end

function Trial:captures()
    -- Full native ring/keyframe collection can pause this fixture-heavy level.
    -- Preserve onset in the ring without back-to-back early captures.
    local phases = {{label="first-action3s", offset=3000}, {label="combat10s", offset=10000}, {label="later18s", offset=18000}}
    for _, phase in ipairs(phases) do
        local remaining = self.born_at+phase.offset-scenario.Time()
        if remaining > 0 then check(scenario.Sleep(math.ceil(remaining))) end
        self:log(string.format("capture_begin=%s target_offset_ms=%d lateness_ms=%.3f",
            phase.label, phase.offset, scenario.Time()-self.born_at-phase.offset))
        local capture = must(self.client.Diagnostics:Capture("terrorsaur-" .. phase.label))
        if capture.snapshot == nil or not capture.snapshot.is_complete then
            error("Terrorsaur observation requires the exact full native/server diagnostic snapshot")
        end
        self:log(string.format("capture=%s manifest=%s snapshot_request=%s state_at=%s complete=%s",
            phase.label, capture.manifest_path, capture.snapshot.request,
            capture.snapshot.state_captured_at, tostring(capture.is_complete)))
        for _, artifact in ipairs(capture.snapshot.artifacts) do
            self:log("artifact=" .. artifact.role .. " path=" .. artifact.path)
        end
    end
    return nil
end

function Trial:run()
    local before = must(self.client.World:SnapshotLiving())
    if before.hero.hit_point < 999999 then error("durable hero restoration not observed before first-aggro admission") end
    self.initial_hp = before.hero.hit_point
    self:log("actual_hero_hp_baseline=" .. tostring(self.initial_hp) .. "; native ambient threat/layout differs from original capture")
    local baseline = must(self.client.Diagnostics:Capture("terrorsaur-before-spawn"))
    if baseline.snapshot == nil or not baseline.snapshot.is_complete then error("missing exact pre-spawn native/server baseline") end
    self:log("before_spawn_manifest=" .. baseline.manifest_path .. " request=" .. baseline.snapshot.request)
    self:log("normal_spawn_begin noun=" .. noun .. "; no controlled spawn, NPC command or hero attack")
    local spawn = must(self.client.World:Spawn(noun))
    self.born_at, self.object_id = scenario.Time(), spawn.object_id
    if self.object_id == 0 or not spawn.is_published or not spawn.is_ai_enabled
        or spawn.instance_id ~= self.pin.instance_id or spawn.pid ~= self.pin.pid
        or spawn.user_id ~= self.pin.user_id or spawn.game_id ~= self.pin.game_id
        or spawn.peer_generation ~= self.pin.peer_generation or spawn.transport_generation ~= self.pin.transport_generation
        or spawn.zone_generation ~= self.pin.zone_generation then
        error("ordinary spawn did not retain the owned published AI-on identity; no replay")
    end
    self:log("spawn_request=" .. spawn.request_id .. " ai=true; time origin is receipt, not native creation")
    check(scenario.Parallel({
        observations = function() return self:observe() end,
        captures = function() return self:captures() end,
    }))
    self:log(string.format("COLLECTION_COMPLETE server_motion=%s hero_damage=%s; correlate raw birth/goal/physics/action records; no native drift pass asserted",
        tostring(self.has_server_motion), tostring(self.has_damage)))
    if not self.has_damage then self:log("INCONCLUSIVE ordinary attack: no hero damage during the twenty-second window") end
    return nil
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-terrorsaur",
        hero_nouns={1667741389,3618328019,749013658}, chain_progression=9}))
    local client = must(profile:Launch({client_id="drift-terrorsaur",launch_mode="normal",timeout_ms=90000}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(10))
    local world = must(client.World:Ready())
    local native = must(client.World:SnapshotNative()).gameplay_state
    if native == nil or not native.is_available or native.controlled_handle == nil then
        error("native controlled hero unavailable before ordinary birth")
    end
    must(client.World:RestoreHero({maximum_hit_point=1000000,hit_point=1000000}))
    local trial = setmetatable({client=client,has_damage=false,has_server_motion=false,pin={
        pid=client.PID,instance_id=client.InstanceID,user_id=world.user_id,game_id=world.game_id,
        peer_generation=world.peer_generation,transport_generation=world.transport_generation,
        zone_generation=world.zone_generation,hero_id=world.hero.object_id,hero_noun=world.hero.noun,
        controlled_handle=native.controlled_handle}}, Trial)
    trial:log("client_build=103 target; issue195 retained note; original archive/comments absent locally; normal AI only, no forced action/target/defeat; raw snapshot required for actual NPC action/locomotion and native mapping")
    local isComplete, failure = pcall(Trial.run, trial)
    if not isComplete then
        local capture, captureError = client.Diagnostics:Capture("terrorsaur-failure")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
end

---Observe Laser Tank ordinary first aggro, introduction and LaserZone delivery.
---#195 ZIP34539565: matching infinity_3 map input, first-tier14 baseline.
---No original threat28 population/marker or pre-report pursuit history is claimed.
local must, check = scenario.Must, scenario.Check
local Trial = {}
Trial.__index = Trial
local noun = "CitadelSpecialThree_2.Noun"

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
    check(scenario.Log(string.format("LASER_TANK_DRIFT t=%.3f since_receipt=%.3f object=%d %s",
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
        error("exact Laser Tank absent from bounded NPC observation; absence is inconclusive")
    end
    if npc == nil or npc.noun:lower() ~= noun:lower() or npc.is_dead or not npc.is_published then
        error("ordinary Laser Tank disappeared, changed identity or died during the Laser Tank observation")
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
    return world, native
end

function Trial:observe()
    local deadline = self.born_at+15000
    repeat
        self:sample()
        check(scenario.Sleep(75))
    until scenario.Time() >= deadline
    return nil
end

function Trial:captures()
    -- Full native ring/keyframe collection can pause this fixture-heavy level.
    -- Preserve onset in the ring without back-to-back early captures.
    local phases = {{label="early2s", offset=2000}, {label="combat7s", offset=7000}, {label="later13s", offset=13000}}
    for _, phase in ipairs(phases) do
        local remaining = self.born_at+phase.offset-scenario.Time()
        if remaining > 0 then check(scenario.Sleep(math.ceil(remaining))) end
        self:log(string.format("capture_begin=%s target_offset_ms=%d lateness_ms=%.3f",
            phase.label, phase.offset, scenario.Time()-self.born_at-phase.offset))
        local capture = must(self.client.Diagnostics:Capture("laser-tank-" .. phase.label))
        if capture.snapshot == nil or not capture.snapshot.is_complete then
            error("Laser Tank observation requires the exact full native/server diagnostic snapshot")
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

function Trial:routePoint(origin,requested)
    local path = must(self.client.World:Path(origin,requested))
    local returned = path.goal and path.goal.position
    self:log("movement_candidate=" .. point(requested) .. " returned=" .. point(returned)
        .. " available=" .. tostring(path.is_available) .. " complete=" .. tostring(path.is_complete)
        .. " truncated=" .. tostring(path.is_truncated) .. " reason=" .. tostring(path.unavailable_reason))
    if not path.is_available or not path.is_complete or path.is_truncated or not returned then return nil end
    local dx,dy = returned.x-requested.x,returned.y-requested.y
    if dx*dx+dy*dy > .25 then return nil end
    for _,position in ipairs(path.points or {}) do
        local px,py = position.x-origin.x,position.y-origin.y
        if px*px+py*py >= 9 then
            local projected = must(self.client.World:Project(position)).projection
            if projected and projected.is_available and projected.is_on_screen then
                self:log("complete_route_waypoint=" .. point(position) .. " destination=" .. point(returned))
                return position
            end
        end
    end
    return nil
end

function Trial:walk(leg)
    self:log("ordinary_route_leg=" .. tostring(leg))
    local deadline = scenario.Time()+5000
    local world,native,gate
    repeat
        world,native = self:sample()
        gate = native.input_gate
        if gate and gate.is_available and gate.controlled_handle == native.controlled_handle
            and gate.frame_sequence == native.frame_sequence and gate.owner_thread_id == native.owner_thread_id
            and gate.is_client_attribute_cache and gate.hit_point and gate.hit_point > 0
            and gate.immobilized and gate.immobilized <= 0 and gate.rooted and gate.rooted <= 0
            and gate.active_definition == 0 and gate.response_definition == 0 and gate.queued_definition == 0
            and gate.pending_movement_active == 0 then break end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    if scenario.Time() >= deadline then
        self:log("UNSUPPORTED movement: necessary native input operands not clear; no input submitted")
        return
    end
    if not world.hero.is_movement_available or not world.hero.movement_position then
        self:log("UNSUPPORTED movement: sampled hero navigation position unavailable")
        return
    end
    local origin,goal = world.hero.movement_position,nil
    if math.abs(native.position.x-origin.x) > .75 or math.abs(native.position.y-origin.y) > .75 then
        self:log("UNSUPPORTED movement: native/sample hero XY mismatch; no pose correction")
        return
    end
    -- The original report supplies an actual lower-floor pose, not an invented height offset.
    goal = self:routePoint(origin,{x=873.5677,y=224.99959,z=100.08802})
    local best_score = -1
    local tank = self.previous_position
    local diagonal = math.sqrt(.5)
    local axes = {{x=-1,y=0},{x=-diagonal,y=diagonal},{x=0,y=1},{x=diagonal,y=diagonal},
        {x=1,y=0},{x=diagonal,y=-diagonal},{x=0,y=-1},{x=-diagonal,y=-diagonal}}
    if not goal then
    for _,radius in ipairs({24,16,8,4}) do
        for _,axis in ipairs(axes) do
            for _,height in ipairs({origin.z,100.08802}) do
                local requested = {x=origin.x+axis.x*radius,y=origin.y+axis.y*radius,z=height}
                local waypoint = self:routePoint(origin,requested)
                if waypoint then
                    local tx,ty = waypoint.x-tank.x,waypoint.y-tank.y
                    local score = tx*tx+ty*ty
                    if score > best_score then
                        goal,best_score = waypoint,score
                    end
                end
            end
        end
    end
    end
    if not goal then self:log("UNSUPPORTED movement: no on-screen waypoint on complete faithful original-floor route or64bounded candidates; no input submitted"); return end
    world,native = self:sample()
    gate = native.input_gate
    local ox,oy = native.position.x-origin.x,native.position.y-origin.y
    if ox*ox+oy*oy > .25 or not gate or not gate.is_available
        or gate.controlled_handle ~= native.controlled_handle or gate.frame_sequence ~= native.frame_sequence
        or gate.owner_thread_id ~= native.owner_thread_id or not gate.is_client_attribute_cache
        or not gate.hit_point or gate.hit_point <= 0 or not gate.immobilized or gate.immobilized > 0
        or not gate.rooted or gate.rooted > 0 or gate.active_definition ~= 0
        or gate.response_definition ~= 0 or gate.queued_definition ~= 0 or gate.pending_movement_active ~= 0 then
        self:log("UNSUPPORTED movement: hero/necessary operands changed during finite planning; no input submitted")
        return
    end
    self:log("normal_walk_begin goal=" .. point(goal) .. "; necessary operands are not complete native admission proof")
    local receipt = must(self.client.World:Click(goal))
    local input = receipt.gameplay_click
    if not receipt.is_processed or not input or not input.is_press_poll_observed or not input.is_release_poll_observed then
        error("Laser Tank ordinary walking input outcome unknown; no replay")
    end
    self:log("normal_walk_receipt retained_handle=" .. tostring(input.retained_handle)
        .. " ground_success=" .. tostring(input.is_native_ground_query_success) .. " chosen=" .. point(input.chosen_ground_point))
    if not input.is_native_ground_query_success or not input.chosen_ground_point or input.retained_handle ~= 0 then
        self:log("UNSUPPORTED movement: exact ordinary ground pick not observed; edge is not replayed")
        return
    end
    local started = scenario.Time()
    self.has_native_hero_motion = false
    self.has_native_hero_arrival = false
    repeat
        world,native = self:sample()
        local dx,dy = native.position.x-origin.x,native.position.y-origin.y
        if dx*dx+dy*dy > 1 then self.has_native_hero_motion=true end
        local nx,ny = native.position.x-goal.x,native.position.y-goal.y
        local sampled = world.hero.is_movement_available and world.hero.movement_position
        if sampled then
            local sx,sy = sampled.x-goal.x,sampled.y-goal.y
            if nx*nx+ny*ny <= .5625 and sx*sx+sy*sy <= .5625 then self.has_native_hero_arrival=true end
        end
        check(scenario.Sleep(150))
    until scenario.Time() >= started+9000
    local capture = must(self.client.Diagnostics:Capture("laser-tank-after-walk-" .. tostring(leg)))
    if not capture.snapshot or not capture.snapshot.is_complete then error("missing exact post-walk evidence") end
    self:log("after_walk_manifest=" .. capture.manifest_path .. " request=" .. capture.snapshot.request
        .. " native_hero_motion=" .. tostring(self.has_native_hero_motion)
        .. " native_and_sampled_arrival=" .. tostring(self.has_native_hero_arrival)
        .. "; NPC pursuit/laser contacts require independent native mapping, not server movement or cast acceptance")
    return self.has_native_hero_motion and self.has_native_hero_arrival
end

function Trial:run()
    local before = must(self.client.World:SnapshotLiving())
    if before.hero.hit_point < 999999 then error("durable hero restoration not observed before first-aggro admission") end
    self.initial_hp = before.hero.hit_point
    self:log("actual_hero_hp_baseline=" .. tostring(self.initial_hp) .. "; native ambient threat/layout differs from original capture")
    local baseline = must(self.client.Diagnostics:Capture("laser-tank-before-spawn"))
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
    if not self.has_damage then self:log("INCONCLUSIVE first AI attack: no hero damage in the fifteen-second window") end
    for leg=1,4 do
        local is_arrived = self:walk(leg)
        if not is_arrived then
            self:log("ordinary_route_stopped: actual native/sample arrival unsupported; no additional input")
            break
        end
        if self.has_server_motion then
            self:log("ordinary_route_stopped: server NPC motion observed; native evidence still required")
            break
        end
    end
    self:log(string.format("COLLECTION_COMPLETE server_motion=%s hero_damage=%s; correlate raw birth/goal/physics/action records; no native drift pass asserted",
        tostring(self.has_server_motion), tostring(self.has_damage)))
    if not self.has_damage then self:log("INCONCLUSIVE ordinary attack: no hero damage in the collected window") end
    return nil
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-laser-tank",
        hero_nouns={454054015,3618328019,749013658}, chain_progression=13}))
    local client = must(profile:Launch({client_id="drift-laser-tank",launch_mode="normal",timeout_ms=90000}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    local configuration = must(client.World:Configure({run_seed_hex="9e890e435b20d7b8",is_ambient_population_suppressed=true}))
    if configuration.run_seed_hex ~= "0x9e890e435b20d7b8" or not configuration.is_ambient_population_suppressed
        or configuration.client_id ~= "drift-laser-tank" or configuration.instance_id ~= client.InstanceID
        or configuration.pid ~= client.PID or configuration.source ~= "server_focused_recipe" then
        error("Laser Tank exact seed/policy/owned configuration receipt unavailable")
    end
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(14))
    local world = must(client.World:Ready())
    local native = must(client.World:SnapshotNative()).gameplay_state
    local catalog = must(client.World:NPCCatalog())
    if catalog.level ~= "infinity_3" or catalog.difficulty ~= 14 then error("expected first-tier infinity_3 unavailable") end
    if world.hero.noun ~= 454054015 or native == nil or not native.is_available or native.controlled_handle == nil then
        error("native controlled hero unavailable before ordinary birth")
    end
    must(client.World:RestoreHero({maximum_hit_point=1000000,hit_point=1000000}))
    local trial = setmetatable({client=client,has_damage=false,has_server_motion=false,pin={
        pid=client.PID,instance_id=client.InstanceID,user_id=world.user_id,game_id=world.game_id,
        peer_generation=world.peer_generation,transport_generation=world.transport_generation,
        zone_generation=world.zone_generation,hero_id=world.hero.object_id,hero_noun=world.hero.noun,
        controlled_handle=native.controlled_handle}}, Trial)
    trial:log("client_build=103 target; issue195 ZIP34539565 retrieved/verified; original chain28 runseed9e890e435b32d7b8 versus actual first-tier14 adjusted9e890e435b20d7b8 preserve only map input0x001a2ac8; original threat/population/marker/history not recreated; normal AI only, no forced action/target/defeat; raw snapshot required for actual NPC action/locomotion and native mapping")
    local isComplete, failure = pcall(Trial.run, trial)
    if not isComplete then
        local capture, captureError = client.Diagnostics:Capture("laser-tank-failure")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
end

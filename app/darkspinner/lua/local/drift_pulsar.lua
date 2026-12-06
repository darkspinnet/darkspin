---#190 Grappling Pulsar pursuit and swipe observation on normal Scaldron1, first-tier22.
---Exact reported rank3 noun; ordinary entry baseline, not original13-2/difficulty50/replay layout.
local must, check = scenario.Must, scenario.Check
local Trial = {}
Trial.__index = Trial
local noun = "VerdanthSpecialThree_Captain_3.Noun"

local function point(p)
    if p == nil then return "unavailable" end
    return string.format("%.5f,%.5f,%.5f",p.x,p.y,p.z)
end

local function distance(a,b)
    local x,y = a.x-b.x,a.y-b.y
    return math.sqrt(x*x+y*y)
end

function Trial:log(message)
    check(scenario.Log(string.format("PULSAR t=%.3f phase=%s object=%d %s",
        scenario.Time(),self.phase or "setup",self.object_id or 0,message)))
end

function Trial:read()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local receipt = must(self.client.World:SnapshotNative())
    local native,pin = receipt.gameplay_state,self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.user_id ~= pin.user_id
        or world.pid ~= pin.pid or world.instance_id ~= pin.instance_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation or world.hero.object_id ~= pin.hero_id
        or world.hero.noun ~= pin.hero_noun or not receipt.is_processed
        or receipt.pid ~= pin.pid or receipt.instance_id ~= pin.instance_id
        or native == nil or not native.is_available or not native.is_world_active or native.position == nil
        or native.controlled_handle ~= pin.handle then
        error("owned process/world/hero/native lifetime changed; no replay")
    end
    if self.frame ~= nil and native.frame_sequence < self.frame then error("native frame regressed") end
    if self.frame ~= native.frame_sequence then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time()-self.frame_at > 2000 then error("native frame stopped advancing") end
    local actor
    for _,candidate in ipairs(world.npcs) do
        if candidate.object_id == self.object_id then actor = candidate; break end
    end
    if self.object_id ~= nil then
        if actor == nil then
            error("exact captain absent from bounded roster; truncated=" .. tostring(world.is_npc_truncated))
        end
        if actor.noun:lower() ~= noun:lower() or actor.is_dead or not actor.is_published then
            error("normal captain identity/death/publication changed")
        end
        if world.is_npc_truncated and not self.truncation_logged then
            self:log("other_npcs_truncated=true; exact captain present; raw dump owns complete evidence")
            self.truncation_logged = true
        end
    end
    if self.initial_hp and world.hero.hit_point < self.initial_hp then self.has_hp_drop = true end
    self:log(string.format("server_at=%s frame=%d native_tick=%d hero_native=%s hero_committed=%s hero_sampled=%s captain_server=%s hp=%.3f",
        world.captured_at,native.frame_sequence,receipt.completed_tick_ms,point(native.position),
        point(world.hero.position),point(world.hero.is_movement_available and world.hero.movement_position or nil),
        point(actor and actor.position),world.hero.hit_point))
    return world,native,actor
end

function Trial:capture(label)
    self:read()
    local capture = must(self.client.Diagnostics:Capture("pulsar-" .. label))
    if not capture.snapshot or not capture.snapshot.is_complete then
        error("pursuit requires the exact complete native/server raw dump")
    end
    self:log("manifest=" .. capture.manifest_path .. " request=" .. capture.snapshot.request
        .. " state_at=" .. capture.snapshot.state_captured_at)
    self:read()
end

function Trial:stage()
    self.phase = "ordinary-entry-local-baseline"
    local catalog = must(self.client.World:NPCCatalog())
    local mission = must(self.client.Mission:SnapshotMission()).state
    if catalog.level:lower() ~= "scaldron_1" or mission.is_replay or mission.is_replay_randomized then
        error("mission22 did not select fresh normal Scaldron1; no substituted terrain")
    end
    local world,native = self:read()
    if not world.hero.is_movement_available or not world.hero.movement_position
        or distance(world.hero.movement_position,native.position) > .75 then
        self:capture("entry-unavailable")
        error("ordinary entry lacks independent native and sampled hero XY agreement")
    end
    local path = must(self.client.World:Path(world.hero.movement_position,world.hero.movement_position))
    if not path.is_available or not path.is_complete or path.is_truncated then
        self:capture("entry-navigation-unavailable")
        error("ordinary local entry lacks a complete bounded hero-layer path")
    end
    self:log("firsttier_mission=22 normal_entry_local_baseline=true; no hero placement; original replay/route/anchor not reconstructed; native="
        .. point(native.position) .. " sampled=" .. point(world.hero.movement_position)
        .. " hero_layer=" .. tostring(path.plan_layer) .. "; normal WorldSpawn owns NPC-specific placement")
    self:capture("before-spawn")
end
function Trial:observe(untilTime)
    repeat self:read(); check(scenario.Sleep(125)) until scenario.Time() >= untilTime
end

function Trial:captures(origin,label,offsets)
    for _,offset in ipairs(offsets or {3000,10000,18000}) do
        local wait = origin+offset-scenario.Time()
        if wait > 0 then check(scenario.Sleep(math.ceil(wait))) end
        self:capture(label .. "-" .. tostring(offset))
    end
end

function Trial:route()
    local world,native,actor = self:read()
    if not world.hero.is_movement_available or not world.hero.movement_position
        or distance(world.hero.movement_position,native.position) > .75 then
        self:log("INCONCLUSIVE route prerequisite: sampled hero lacks native XY agreement")
        return nil
    end
    local start = world.hero.movement_position
    local paths = {}
    for _,offset in ipairs({{x=-16,y=0},{x=0,y=16},{x=0,y=-16},{x=16,y=0},
        {x=-12,y=12},{x=-12,y=-12},{x=12,y=12},{x=12,y=-12}}) do
        local requested = {x=start.x+offset.x,y=start.y+offset.y,z=start.z}
        local path = must(self.client.World:Path(start,requested))
        if path.is_available and path.is_complete and not path.is_truncated and path.goal
            and #path.points >= 2 and distance(path.goal.position,start) >= 8
            and distance(path.goal.position,start) <= 22 then
            local goal = path.goal.position
            local projection = must(self.client.World:Project(goal)).projection
            local dx,dy = goal.x-start.x,goal.y-start.y
            local direct = distance(start,goal)
            local bend,length = 0,0
            for index,p in ipairs(path.points) do
                bend = math.max(bend,math.abs(dx*(p.y-start.y)-dy*(p.x-start.x))/direct)
                if index > 1 then length = length+distance(p,path.points[index-1]) end
            end
            self:log(string.format("route_candidate=%s complete=true points=%d length=%.3f bend=%.3f onscreen=%s",
                point(goal),#path.points,length,bend,tostring(projection and projection.is_on_screen)))
            if projection and projection.is_available and projection.is_on_screen and length <= 32 then
                paths[#paths+1]={path=path,bend=bend,start=start}
                self:log("path_layer=" .. tostring(path.plan_layer) .. " candidate=" .. #paths)
                for index,p in ipairs(path.points) do self:log("path_point=" .. index .. " position=" .. point(p)) end
            end
        end
    end
    if #paths == 0 then self:log("INCONCLUSIVE route prerequisite: no complete bounded on-screen route") end
    return paths
end

local function inputReady(native)
    local gate=native.input_gate
    return gate and gate.is_available and gate.controlled_handle==native.controlled_handle
        and gate.frame_sequence==native.frame_sequence and gate.owner_thread_id==native.owner_thread_id
        and gate.is_client_attribute_cache and gate.hit_point and gate.hit_point>0
        and gate.immobilized and gate.immobilized<=0 and gate.rooted and gate.rooted<=0
        and gate.active_definition==0 and gate.response_definition==0 and gate.queued_definition==0
        and gate.pending_movement_active==0
end

function Trial:selectRoute(paths)
    local world,native,actor=self:read()
    local selected,best
    for _,candidate in ipairs(paths or {}) do
        local goal=candidate.path.goal.position
        if distance(native.position,candidate.start)<=.75 and inputReady(native)
            and (not actor or distance(goal,actor.position)>distance(native.position,actor.position)+6) then
            local score=candidate.bend*10+distance(goal,native.position)
            if not best or score>best then selected,best=candidate.path,score end
        end
    end
    if selected then
        self:log("selected_normal_escape=" .. point(selected.goal.position)
            .. "; no corner pass is implied; logged path points establish actual route geometry")
    else self:log("INCONCLUSIVE escape prerequisite: input readiness/away route changed; no input submitted") end
    return selected
end

function Trial:walk(path)
    local world,native = self:read()
    local start,goal = native.position,path.goal.position
    if not inputReady(native) then self:log("INCONCLUSIVE native input operands changed; no input submitted");return end
    local projection=must(self.client.World:Project(goal)).projection
    if not projection or not projection.is_available or not projection.is_on_screen then
        self:log("INCONCLUSIVE route no longer visible; no input submitted");return
    end
    local input = must(self.client.World:Click(goal))
    if not input.is_processed or not input.gameplay_click
        or not input.gameplay_click.is_press_poll_observed or not input.gameplay_click.is_release_poll_observed
        or not input.gameplay_click.is_native_ground_query_success or input.gameplay_click.retained_handle~=0 then
        error("normal walking input edge outcome unknown; no replay")
    end
    self:log("single_normal_ground_input=true goal=" .. point(goal))
    local deadline,isArrived,hasDisplacement = scenario.Time()+14000,false,false
    repeat
        world,native = self:read()
        hasDisplacement = hasDisplacement or distance(native.position,start) > 3
        if world.hero.is_movement_available and world.hero.movement_position
            and distance(native.position,goal) <= .75 and distance(world.hero.movement_position,goal) <= .75 then
            isArrived = true; break
        end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    self:log("native_walk_displacement=" .. tostring(hasDisplacement) .. " independent_xy_arrival=" .. tostring(isArrived)
        .. " actual_native=" .. point(native.position) .. "; authored Puller interruption is not input failure proof")
    if not isArrived then self:log("INCONCLUSIVE route arrival; inspect actual Puller/FastSwipe/movement events, never replay") end
end

function Trial:collect()
    self:stage()
    local before = must(self.client.World:SnapshotLiving())
    self.initial_hp = before.hero.hit_point
    -- Plan before ordinary spawn, so expensive geometry/raw capture does not
    -- consume the captain's normal introduction before the escape input.
    local paths=self:route()
    local readyDeadline=scenario.Time()+6000
    repeat
        local world,native=self:read()
        if inputReady(native) then break end
        check(scenario.Sleep(150))
    until scenario.Time()>=readyDeadline
    self.phase = "normal-captain-first-action"
    local spawn = must(self.client.World:Spawn(noun))
    if spawn.object_id == 0 or not spawn.is_published or not spawn.is_ai_enabled
        or spawn.pid ~= self.pin.pid or spawn.instance_id ~= self.pin.instance_id
        or spawn.user_id ~= self.pin.user_id
        or spawn.game_id ~= self.pin.game_id or spawn.peer_generation ~= self.pin.peer_generation
        or spawn.transport_generation ~= self.pin.transport_generation or spawn.zone_generation ~= self.pin.zone_generation then
        error("ordinary captain birth identity/publication unavailable; no replay")
    end
    self.object_id = spawn.object_id
    local admissionWorld,heroNative,captain = self:read()
    self:log("npc_footprint_placement=true; server scenario_spawn_placement records exact installed layer/radius and requested/admitted point; admitted="
        .. point(captain.position) .. " hero_native=" .. point(heroNative.position) .. " observed_at=" .. admissionWorld.captured_at
        .. "; actual native captain root still requires mapped raw probe comparison; no birth parity asserted")
    local origin = scenario.Time()
    self:log("normal_targeted_spawn_request=" .. spawn.request_id
        .. "; no SetAI/Cast/NPC Move/teleport; receipt time is not native birth; captain intro/adds remain ordinary")
    local firstPath=self:selectRoute(paths)
    check(scenario.Parallel({
        movement=function()
            if firstPath then self:walk(firstPath) end
            self:observe(origin+26000)
        end,
        captures=function() self:captures(origin,"intro-escape-pull-swipe",{3000,12000,24000}) end,
    }))
    self:log("first_action_hero_hp_drop=" .. tostring(self.has_hp_drop)
        .. "; this is not isolated captain swipe hit proof; raw native animation/combat source IDs decide")
    self.phase = "normal-hero-walk-pursuit"
    local path = self:selectRoute(self:route())
    if path then
        origin = scenario.Time()
        check(scenario.Parallel({walk=function() self:walk(path);self:observe(origin+19000) end,
            captures=function() self:captures(origin,"walk-arrival-attack") end}))
    end
    self:log("COLLECTION_COMPLETE; correlate native IDs/full handles, full352/partial340/stop distances, both raw movers,0x91 goals,0x90/0x92 corrections and per-hit0xBA source/target poses; no drift/range pass asserted")
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-pulsar",hero_nouns={1667741389,3618328019,749013658},chain_progression=21}))
    local client = must(profile:Launch({client_id="drift-pulsar",launch_mode="normal",timeout_ms=90000}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(22))
    local world = must(client.World:Ready())
    local native = must(client.World:SnapshotNative()).gameplay_state
    if not native or not native.is_available or not native.position or not native.controlled_handle then
        error("initial native controlled hero prerequisite unavailable")
    end
    must(client.World:RestoreHero({maximum_hit_point=1000000,hit_point=1000000}))
    local trial = setmetatable({client=client,has_hp_drop=false,pin={pid=client.PID,instance_id=client.InstanceID,
        user_id=world.user_id,game_id=world.game_id,peer_generation=world.peer_generation,
        transport_generation=world.transport_generation,zone_generation=world.zone_generation,
        hero_id=world.hero.object_id,hero_noun=world.hero.noun,handle=native.controlled_handle}},Trial)
    local isComplete,failure = pcall(Trial.collect,trial)
    if not isComplete then
        local capture,captureError = client.Diagnostics:Capture("pulsar-failed")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
end

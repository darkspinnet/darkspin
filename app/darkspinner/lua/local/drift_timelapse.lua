---#190 ZIP34516937: native Vex Delta Time Lapse, stationary and walking caster.
---103 chunk525 d74f24f1...: radius10, base hit .2s, release1s, cooldown12s.
---Deadline is timing-scaled; actual dispatch/0xBA/native timestamps settle it.
---Hostile non-fixtures receive base damage even without recent damage; no facing arc.
local must,check = scenario.Must,scenario.Check
local Trial = {}
Trial.__index = Trial
local heroNoun,abilityID,basicID = 1077715391,566463862,76484880

local function point(p)
    return p and string.format("%.5f,%.5f,%.5f",p.x,p.y,p.z) or "unavailable"
end
local function distance(a,b)
    local x,y,z = a.x-b.x,a.y-b.y,a.z-b.z
    return math.sqrt(x*x+y*y+z*z)
end
local function distanceXY(a,b)
    local x,y=a.x-b.x,a.y-b.y
    return math.sqrt(x*x+y*y)
end
local function dispatch(world)
    return world.ability and world.ability.last_dispatch
end
function Trial:log(message)
    check(scenario.Log(string.format("TIMELAPSE t=%.3f case=%s %s",scenario.Time(),self.case or "setup",message)))
end
function Trial:read(label)
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local receipt = must(self.client.World:SnapshotNative())
    local native,pin = receipt.gameplay_state,self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.pid ~= pin.pid or world.instance_id ~= pin.instance_id
        or world.user_id ~= pin.user_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation or world.hero.object_id ~= pin.hero_id
        or world.hero.noun ~= heroNoun or world.is_npc_truncated or not receipt.is_processed
        or receipt.pid ~= pin.pid or receipt.instance_id ~= pin.instance_id or not native
        or not native.is_available or not native.is_world_active or not native.is_rig_ready
        or not native.position or native.controlled_handle ~= pin.handle then
        error("Time Lapse process/hero/native lifetime unavailable; no replay")
    end
    if self.frame and native.frame_sequence < self.frame then error("native frame regressed") end
    if self.frame ~= native.frame_sequence then self.frame_at=scenario.Time() end
    self.frame=native.frame_sequence
    if scenario.Time()-self.frame_at > 2000 then error("native frame stopped advancing") end
    if label then
        self:log("sample=" .. label .. " at=" .. world.captured_at .. " frame=" .. native.frame_sequence
            .. " native=" .. point(native.position) .. " committed=" .. point(world.hero.position)
            .. " sampled=" .. point(world.hero.is_movement_available and world.hero.movement_position or nil)
            .. " mana=" .. world.hero.mana_point)
    end
    for _,victim in ipairs(self.victims) do
        local actor = must(victim.handle:Snapshot())
        if not actor.is_available or actor.is_ai_enabled or actor.pid ~= pin.pid
            or actor.instance_id ~= pin.instance_id or actor.identity.object_id ~= victim.handle.ObjectID
            or actor.identity.user_id ~= pin.user_id or actor.identity.game_id ~= pin.game_id
            or actor.identity.peer_generation ~= pin.peer_generation
            or actor.identity.transport_generation ~= pin.transport_generation
            or actor.identity.zone_generation ~= pin.zone_generation then
            error("Time Lapse controlled victim identity changed")
        end
        local npc
        for _,candidate in ipairs(world.npcs) do
            if candidate.object_id == victim.handle.ObjectID then npc=candidate; break end
        end
        if not npc or npc.is_fixture or not npc.is_hostility_available or not npc.is_hostile then
            error("unsupported prerequisite: exact hostile non-fixture victim unavailable")
        end
        victim.latest=actor
        if label then
            self:log("roster=" .. label .. " label=" .. victim.label .. " object=" .. victim.handle.ObjectID
                .. " hp=" .. actor.hit_point .. " dead=" .. tostring(actor.is_dead)
                .. " server=" .. point(actor.position) .. " distance_from_native_caster="
                .. distance(actor.position,native.position)
                .. "; victim native root/footprint eligibility requires mapped raw snapshot")
        end
    end
    return world,native
end
function Trial:capture(label)
    self:read(label)
    local capture=must(self.client.Diagnostics:Capture("timelapse-" .. self.case .. "-" .. label))
    if not capture.snapshot or not capture.snapshot.is_complete then error("raw Time Lapse capture incomplete") end
    self:log("capture=" .. label .. " manifest=" .. capture.manifest_path .. " request=" .. capture.snapshot.request
        .. " state_at=" .. capture.snapshot.state_captured_at)
end
function Trial:waitGate()
    local deadline=scenario.Time()+10000
    repeat
        local world,native=self:read()
        local g=native.input_gate
        if g and g.is_available and g.controlled_handle == native.controlled_handle
            and g.frame_sequence == native.frame_sequence and g.owner_thread_id == native.owner_thread_id
            and g.is_client_attribute_cache and g.hit_point and g.hit_point > 0
            and g.immobilized and g.immobilized <= 0 and g.rooted and g.rooted <= 0
            and g.active_definition == 0 and g.response_definition == 0 and g.queued_definition == 0
            and g.pending_movement_active == 0 then
            self:log("necessary_input_gates_clear=true frame=" .. native.frame_sequence
                .. " tick=" .. tostring(g.sampled_tick_ms) .. "; modifier/native admission remains independent")
            return world,native
        end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    error("unsupported prerequisite: native input gate operands not observed clear; no edge submitted")
end
function Trial:choosePoint(origin,start,radius,label,isScreenRequired)
    for _,angle in ipairs({0,45,90,135,180,225,270,315}) do
        if label == "fresh-near" then angle=(angle+90)%360 end
        local radians=angle*math.pi/180
        local requested={x=origin.x+radius*math.cos(radians),y=origin.y+radius*math.sin(radians),z=origin.z}
        local path=must(self.client.World:Path(start,requested))
        self:log("preflight=" .. label .. " angle=" .. angle .. " actual_start=" .. point(start)
            .. " requested=" .. point(requested) .. " returned=" .. point(path.goal and path.goal.position)
            .. " available=" .. tostring(path.is_available) .. " complete=" .. tostring(path.is_complete)
            .. " truncated=" .. tostring(path.is_truncated) .. " reason=" .. tostring(path.unavailable_reason)
            .. " layer=" .. tostring(path.plan_layer) .. " footprint_radius=" .. tostring(path.footprint_radius)
            .. " max_projection_distance=" .. tostring(path.max_projection_distance))
        if path.is_available and path.is_complete and not path.is_truncated and path.goal
            and distanceXY(path.goal.position,requested) < .4 then
            local p=must(self.client.World:Project(path.goal.position)).projection
            self:log("preflight_screen=" .. label .. " angle=" .. angle
                .. " available=" .. tostring(p and p.is_available) .. " on_screen=" .. tostring(p and p.is_on_screen))
            if not isScreenRequired or p and p.is_available and p.is_on_screen then
                self:log("readonly_geometry=" .. label .. " angle=" .. angle .. " actual_start=" .. point(start)
                    .. " goal=" .. point(path.goal.position) .. " hero_layer=" .. path.plan_layer
                    .. "; hero-footprint preflight does not certify NPC projection")
                return path.goal.position
            end
        end
    end
    return nil
end
function Trial:stage(isWalking)
    local world,native=self:waitGate()
    if not world.hero.is_movement_available or distance(native.position,world.hero.movement_position) > .8 then
        error("unsupported prerequisite: native/sample caster disagreement")
    end
    local origin=world.hero.movement_position
    self.walk_goal=nil
    if isWalking then
        self.walk_goal=self:choosePoint(origin,native.position,8,"optional-walk",true)
        if not self.walk_goal then error("unsupported optional walking prerequisite: no bounded mesh route") end
    end
    -- The positive near case must not depend on finding a far point across
    -- the starter ledge. Optional far controls are explicitly uncollected.
    self:log("optional_far_control=uncollected; near eligible caster/victim observations are primary")
    for _,spec in ipairs({{label="recent-near",radius=3},{label="fresh-near",radius=5}}) do
        local handle=must(self.client.World:SpawnControlledNPC("CitadelBasicGunner.Noun"))
        local victim={handle=handle,label=spec.label}
        self.victims[#self.victims+1]=victim
        self:read()
        -- Spawn placement can differ from both the native hero and its last
        -- committed server pose. Read the admitted actor before path queries.
        local destination=self:choosePoint(origin,victim.latest.position,spec.radius,spec.label,true)
        if not destination then error("unsupported prerequisite: no preflighted near victim geometry") end
        -- One selected candidate gets one ordinary Move. A real NPC-layer
        -- rejection aborts this phase; no blind alternate Move is attempted.
        local moved=must(handle:Move(destination))
        if not moved.is_completed or not moved.is_response_committed or not moved.is_projected_destination_available
            or not moved.projected_destination or distanceXY(moved.projected_destination,destination) > .75 then
            error("unsupported prerequisite: victim mesh staging unavailable")
        end
        self:log("staged=" .. spec.label .. " object=" .. handle.ObjectID .. " requested=" .. point(destination)
            .. " retained=" .. point(moved.projected_destination))
    end
    check(scenario.Sleep(650))
    self:capture("roster-staged")
end
function Trial:recentDamage()
    local world=self:waitGate()
    local victim=self.victims[1]
    local before=victim.latest.hit_point
    local previous=dispatch(world) and dispatch(world).revision or 0
    local p=victim.latest.position
    local aim={x=p.x,y=p.y,z=p.z+1.5}
    local held=must(self.client.World:Hold(aim,150))
    local edge=held.gameplay_click
    if not held.is_processed or not edge or not edge.is_press_poll_observed or not edge.is_release_poll_observed then
        error("native basic edge unavailable; no replay")
    end
    local deadline=scenario.Time()+3000
    local isExact=false
    repeat
        world=self:read("recent-damage-window")
        local d=dispatch(world)
        if d and d.revision > previous then
            if d.revision ~= previous+1 or d.actor_object_id ~= self.pin.hero_id or d.ability_id ~= basicID
                or d.ability_asset ~= "TimeRavagerBasic" or d.slot ~= "basic"
                or d.target_object_id ~= victim.handle.ObjectID then error("unexpected basic dispatch; no replay") end
            isExact=true
        end
        if isExact and victim.latest.hit_point < before then break end
        check(scenario.Sleep(75))
    until scenario.Time() >= deadline
    if not isExact or victim.latest.is_dead or victim.latest.hit_point >= before then
        error("unsupported prerequisite: ordinary recent-damage victim did not survive an observed hit")
    end
    self:log("recent_damage_observed=" .. (before-victim.latest.hit_point) .. " object=" .. victim.handle.ObjectID)
    self:waitGate()
end
function Trial:startWalk()
    local world,native=self:waitGate()
    local start=native.position
    local click=must(self.client.World:Click(self.walk_goal))
    local edge=click.gameplay_click
    if not click.is_processed or not edge or not edge.is_press_poll_observed or not edge.is_release_poll_observed
        or not edge.is_native_ground_query_success or not edge.chosen_ground_point
        or edge.retained_handle == self.pin.handle or distanceXY(edge.chosen_ground_point,start) < 6 then
        error("unsupported prerequisite: ordinary walk ground selection unavailable; no replay")
    end
    local deadline=scenario.Time()+1800
    repeat
        world,native=self:read("walk-before-cast")
        if distanceXY(native.position,start) > .15 then
            self.walk_last=native.position
            self:log("native_walk_displacement_xy=" .. distanceXY(native.position,start)
                .. "; subsequent cast may stop movement and must be observed")
            return
        end
        check(scenario.Sleep(25))
    until scenario.Time() >= deadline
    error("unsupported prerequisite: native walking displacement not observed")
end
function Trial:cast()
    local world,native=self:read("before-cast")
    if self.case == "walking" then
        if distanceXY(native.position,self.walk_goal) < .75 or not self.walk_last
            or distanceXY(native.position,self.walk_last) < .03 then
            error("unsupported prerequisite: caster was not still walking before hotbar input")
        end
        self:log("precast_native_displacement_xy=" .. distanceXY(native.position,self.walk_last))
    end
    local window=must(self.client.UI:InspectWindow()).window
    if not window or window.width ~= 1280 or window.height ~= 720 then error("unsupported native hotbar geometry") end
    local previous=dispatch(world) and dispatch(world).revision or 0
    for _,v in ipairs(self.victims) do v.before_hp=v.latest.hit_point end
    local submitted=scenario.Time()
    local button=must(self.client.UI:Click(575,655))
    if not button.is_processed then error("Time Lapse hotbar edge unknown; no replay") end
    local isExact,isAimed,isCaptured=false,false,false
    local deadline=submitted+3000
    repeat
        world,native=self:read("cast-window")
        local d=dispatch(world)
        if d and d.revision > previous then
            if d.revision ~= previous+1 or d.actor_object_id ~= self.pin.hero_id or d.ability_id ~= abilityID
                or d.ability_asset ~= "TimeRavagerActive" or d.slot ~= "special_two" then
                error("unexpected semantic dispatch; no replay")
            end
            if not isExact then self:log("exact_dispatch revision=" .. d.revision .. " at=" .. d.at
                .. " actual_target=" .. d.target_object_id .. "; accepted is not a damage verdict") end
            isExact=true
        end
        if not isExact and not isAimed and scenario.Time()-submitted >= 300 then
            -- AutoTarget may dispatch on the hotbar itself. Submit one ordinary
            -- aim only if no semantic dispatch was observed; never replay a cast.
            local p=self.victims[1].latest.position
            local click=must(self.client.World:Click({x=p.x,y=p.y,z=p.z+1.5}))
            local edge=click.gameplay_click
            if not click.is_processed or not edge or not edge.is_press_poll_observed
                or not edge.is_release_poll_observed then error("Time Lapse aim polls unavailable") end
            isAimed=true
            submitted=scenario.Time()
        end
        if isExact and not isCaptured and scenario.Time()-submitted >= 200 then
            self:capture("nominal-deadline-window")
            self:log("deadline_capture base_ms=200; timing projection and actual0xBA/server callbacks determine exact deadline")
            isCaptured=true
        end
        check(scenario.Sleep(25))
    until scenario.Time() >= deadline
    if not isExact then error("Time Lapse dispatch unobserved; no replay") end
    self:capture("settled")
    for _,v in ipairs(self.victims) do self:log("hp_delta label=" .. v.label .. " object=" .. v.handle.ObjectID
        .. " delta=" .. (v.latest.hit_point-v.before_hp)) end
    self:log("COLLECTION_COMPLETE; actual native caster/victim roots, hostile non-fixture eligibility, recent damage, deadline and effects need correlated review; zero hits do not establish admission failure")
end
function Trial:runCase(isWalking)
    self:stage(isWalking)
    self:recentDamage()
    if not isWalking then
        local world,native=self:waitGate()
        local start=native.position
        check(scenario.Sleep(200))
        world,native=self:read("stationary-prerequisite")
        if distance(native.position,start) > .1 then error("unsupported prerequisite: stationary caster drifted") end
    end
    self:capture("before-input")
    if isWalking then self:startWalk() end
    self:cast()
end
function Trial:cleanup()
    self:log("controlled_fixture_cleanup=true; retirement is not combat-death proof")
    for _,v in ipairs(self.victims) do must(v.handle:Retire()) end
    self.victims={}
end
function Trial:run()
    self.case="stationary"
    self:runCase(false)
    self:cleanup()
    check(scenario.Sleep(13000))
    self.case="walking"
    local isComplete,failure=pcall(Trial.runCase,self,true)
    if not isComplete then
        self:log("OPTIONAL_WALKING_UNSUPPORTED reason=" .. tostring(failure)
            .. "; stationary near-case evidence remains complete; no replay")
        local capture,captureError=self.client.Diagnostics:Capture("timelapse-walking-unsupported")
        self:log("optional_capture=" .. tostring(capture and capture.manifest_path or captureError))
        return
    end
    self:cleanup()
end
return function()
    check(scenario.RequireAPI(1))
    local server=must(scenario.StartServer({}))
    local profile=must(server:CreateProfile({name="drift-timelapse",hero_nouns={heroNoun,185979955,117394854},chain_progression=1}))
    local client=must(profile:Launch({client_id="drift-timelapse",launch_mode="normal",timeout_ms=90000}))
    must(client:Login()); must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation)); must(client.Mission:Enter(1))
    local world=must(client.World:Ready())
    local native=must(client.World:SnapshotNative()).gameplay_state
    if not native or not native.position or not native.controlled_handle or world.hero.noun ~= heroNoun then
        error("initial indexed Vex Delta native prerequisite unavailable")
    end
    local trial=setmetatable({client=client,victims={},pin={pid=client.PID,instance_id=client.InstanceID,
        user_id=world.user_id,game_id=world.game_id,peer_generation=world.peer_generation,
        transport_generation=world.transport_generation,zone_generation=world.zone_generation,
        hero_id=world.hero.object_id,handle=native.controlled_handle}},Trial)
    local isComplete,failure=pcall(Trial.run,trial)
    if not isComplete then
        local capture,captureError=client.Diagnostics:Capture("timelapse-failed")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
end

---Reported build-103 terrain through fresh first-tier missions; not threat45 reproduction.
---Reserve-hero staging precedes the real Sage passive or SummonSprite producer.
local must, check = scenario.Must, scenario.Check
local Trial = {}
Trial.__index = Trial

local function planarDistance(a,b)
    local x,y = a.x-b.x,a.y-b.y
    return math.sqrt(x*x+y*y)
end

local function point(position)
    return string.format("%.5f,%.5f,%.5f",position.x,position.y,position.z)
end

function Trial:log(message)
    check(scenario.Log(string.format("TERRAIN_DRIFT t=%.3f hero=%s phase=%s %s",
        scenario.Time(),self.hero,self.phase,message)))
end

function Trial:pinHero(expectedNoun)
    local world = must(self.client.World:SnapshotLiving())
    local probe = must(self.client.World:SnapshotNative())
    local native = probe.gameplay_state
    if world.hero.noun ~= expectedNoun or not probe.is_processed or native == nil
        or not native.is_available or not native.is_world_active or native.position == nil
        or not native.is_rig_ready or native.controlled_handle == nil then
        error("expected native companion-owner hero unavailable")
    end
    self.pin = {pid=self.client.PID,instance_id=self.client.InstanceID,user_id=world.user_id,
        game_id=world.game_id,peer_generation=world.peer_generation,transport_generation=world.transport_generation,
        zone_generation=world.zone_generation,hero_id=world.hero.object_id,hero_noun=expectedNoun,
        controlled_handle=native.controlled_handle}
    self.frame,self.frame_at = native.frame_sequence,scenario.Time()
    self:log(string.format("pid=%d instance=%s game=%d peer=%d transport=%d zone=%d owner=%d handle=%d noun=%d",
        self.pin.pid,self.pin.instance_id,self.pin.game_id,self.pin.peer_generation,self.pin.transport_generation,
        self.pin.zone_generation,self.pin.hero_id,self.pin.controlled_handle,expectedNoun))
end

function Trial:read()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local probe = must(self.client.World:SnapshotNative())
    local native,pin = probe.gameplay_state,self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.user_id ~= pin.user_id
        or world.pid ~= pin.pid or world.instance_id ~= pin.instance_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation or world.hero.object_id ~= pin.hero_id
        or world.hero.noun ~= pin.hero_noun or not probe.is_processed or probe.pid ~= pin.pid
        or probe.instance_id ~= pin.instance_id or native == nil or not native.is_available
        or not native.is_world_active or native.controlled_handle ~= pin.controlled_handle
        or native.position == nil then error("owned companion-owner identity or native observation changed; no replay") end
    if native.frame_sequence < self.frame then error("native frame sequence moved backward") end
    if native.frame_sequence ~= self.frame then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time()-self.frame_at > 2000 then error("native owner frame stopped advancing") end
    self:log(string.format("owner=%d frame=%d server_at=%s native=%s server=%s",
        pin.hero_id,native.frame_sequence,world.captured_at,point(native.position),point(world.hero.position)))
    return world,native
end

function Trial:capture(label)
    self:read()
    local capture = must(self.client.Diagnostics:Capture(self.hero .. "-" .. label))
    if capture.snapshot == nil or not capture.snapshot.is_complete then
        error("terrain collection requires the exact raw native/server snapshot")
    end
    self:log("manifest=" .. capture.manifest_path)
    self:read()
end

function Trial:stage(job)
    self.phase = "reserve-staging"
    self:pinHero(1667741389)
    local mission = must(self.client.Mission:SnapshotMission()).state
    local catalog = must(self.client.World:NPCCatalog())
    if catalog.level:lower() ~= job.level or mission.is_replay_randomized or mission.is_replay then
        error("fresh first-tier mission did not select the exact installed terrain")
    end
    self:log(string.format("level=%s mission=%d original_threat=45 terrain_only=true anchor=%s; anchor Z guides mesh query, never native output",
        catalog.level,job.stage,point(job.anchor)))
    local world,native = self:read()
    local path
    for _,offset in ipairs({{x=0,y=0},{x=0.5,y=0},{x=-0.5,y=0},{x=0,y=0.5},{x=0,y=-0.5}}) do
        local localStart = {x=job.anchor.x+offset.x,y=job.anchor.y+offset.y,z=job.anchor.z}
        local candidate = must(self.client.World:Path(localStart,job.anchor))
        self:log(string.format("local_projection_start=%s available=%s complete=%s reason=%s",
            point(localStart),tostring(candidate.is_available),tostring(candidate.is_complete),tostring(candidate.unavailable_reason)))
        if candidate.is_available and candidate.is_complete and candidate.goal
            and planarDistance(candidate.goal.position,job.anchor) <= 0.75 then
            path = candidate
            break
        end
    end
    if path == nil then
        self:log("INCONCLUSIVE staging: no complete bounded destination-local mesh projection at reported XY")
        self:capture("staging-unavailable")
        return false
    end
    self:log("cross_component_fixture=true; destination-local projection does not establish a walkable route from mission spawn")
    self:log("staging_requested=" .. point(job.anchor) .. " mesh_goal=" .. point(path.goal.position))
    self:capture("staging-before")
    must(self.client.World:PlaceHero(path.goal.position))
    local deadline,isArrived = scenario.Time()+6000,false
    repeat
        world,native = self:read()
        if planarDistance(native.position,job.anchor) <= 0.75 and world.hero.is_movement_available
            and planarDistance(world.hero.movement_position,job.anchor) <= 0.75 then
            isArrived = true
            break
        end
        check(scenario.Sleep(150))
    until scenario.Time() >= deadline
    self:capture("staging-after")
    if not isArrived then error("native owner and server motion projection did not reach staging XY; no replay") end
    self:log("staging_native=" .. point(native.position) .. " server_motion=" .. point(world.hero.movement_position)
        .. "; actual native Z retained; native pet height is independent")
    must(self.client.World:SelectHero(job.slot))
    self:pinHero(job.noun)
    return true
end

function Trial:wait(duration)
    local deadline = scenario.Time()+duration
    repeat self:read(); check(scenario.Sleep(250)) until scenario.Time() >= deadline
end

function Trial:planningStart(world,native)
    if not world.hero.is_movement_available or world.hero.movement_position == nil
        or planarDistance(world.hero.movement_position,native.position) > 0.75 then
        self:log("INCONCLUSIVE planning: owned server mesh pose lacks fresh native XY agreement")
        return nil
    end
    self:log("planning_mesh_start=" .. point(world.hero.movement_position) .. " actual_native=" .. point(native.position)
        .. "; server mesh height is a planning operand, not native height proof")
    return world.hero.movement_position
end

function Trial:summonSprite()
    self.phase = "normal-random-slot-summon"
    local window = must(self.client.UI:InspectWindow()).window
    if window == nil or window.width ~= 1280 or window.height ~= 720 then
        error("SummonSprite native hotbar requires verified1280x720 client layout")
    end
    local before,native = self:read()
    if before.ability == nil then error("server dispatch observation unavailable before summon") end
    local previous = before.ability.last_dispatch and before.ability.last_dispatch.revision or 0
    local aim = {x=native.position.x+2,y=native.position.y,z=native.position.z}
    local projection = must(self.client.World:Project(aim)).projection
    if projection == nil or not projection.is_available or not projection.is_on_screen then
        error("SummonSprite native aim is off screen before input")
    end
    self:capture("summon-before")
    local hotbar = must(self.client.UI:Click(605,655))
    if not hotbar.is_processed then error("random hotbar edge unprocessed; no replay") end
    check(scenario.Sleep(300))
    local input = must(self.client.World:Click(aim))
    if not input.is_processed or not input.gameplay_click
        or not input.gameplay_click.is_press_poll_observed
        or not input.gameplay_click.is_release_poll_observed then
        error("SummonSprite native world input incomplete; no replay")
    end
    local deadline,isDispatched = scenario.Time()+6000,false
    repeat
        local world = self:read()
        local dispatch = world.ability and world.ability.last_dispatch
        if dispatch and dispatch.revision > previous then
            if dispatch.revision ~= previous+1 or dispatch.actor_object_id ~= self.pin.hero_id
                or dispatch.ability_id ~= 3912788931 or dispatch.ability_asset ~= "SummonSprite"
                or dispatch.slot ~= "random" then error("unexpected dispatch after single SummonSprite input") end
            self:log(string.format("summon_dispatch=%d ability=%d at=%s; dispatch is not companion birth proof",
                dispatch.revision,dispatch.ability_id,dispatch.at))
            isDispatched = true
            break
        end
        check(scenario.Sleep(100))
    until scenario.Time() >= deadline
    if not isDispatched then error("SummonSprite input lacked exact server dispatch; no replay") end
    self:wait(3000)
    self:capture("summon-after")
end

function Trial:move(label,goal)
    self.phase = label
    local world,native = self:read()
    local startNativeZ = native.position.z
    local meshStart = self:planningStart(world,native)
    if meshStart == nil then return end
    local path = must(self.client.World:Path(meshStart,goal))
    if not path.is_available or not path.is_complete or not path.goal then
        self:log("INCONCLUSIVE route prerequisite: no complete path for " .. label)
        return
    end
    goal = path.goal.position
    local projection = must(self.client.World:Project(goal)).projection
    if projection == nil or not projection.is_available or not projection.is_on_screen then
        self:log("INCONCLUSIVE route prerequisite: native projected destination is off screen for " .. label)
        return
    end
    self:log("requested=" .. point(path.requested_goal) .. " projected=" .. point(goal))
    self:capture(label .. "-before")
    local input = must(self.client.World:Click(goal))
    if not input.is_processed or not input.gameplay_click
        or not input.gameplay_click.is_press_poll_observed
        or not input.gameplay_click.is_release_poll_observed then
        error("normal owner movement input incomplete; no replay")
    end
    local deadline,isArrived,hasMidCapture = scenario.Time()+14000,false,false
    repeat
        world,native = self:read()
        if planarDistance(native.position,goal) <= 0.75 then isArrived = true; break end
        if not hasMidCapture then self:capture(label .. "-moving"); hasMidCapture = true end
        check(scenario.Sleep(150))
    until scenario.Time() >= deadline
    self:capture(label .. "-arrival")
    if not isArrived then error("native owner did not reach route destination; no replay") end
    self:wait(3500)
    self:capture(label .. "-settled")
    self:log("native_owner_xy_arrival=true actual_native=" .. point(native.position)
        .. "; correlate companion follow/height and stopping independently")
    self:log(string.format("route_native_height_change=%.5f; server path slope is not native height proof",
        native.position.z-startNativeZ))
end

function Trial:routes()
    self.phase = "geometry"
    local world,native = self:read()
    local start = self:planningStart(world,native)
    if start == nil then return end
    local straight,corner,slope
    for _,offset in ipairs({{x=6,y=0},{x=0,y=6},{x=-6,y=0},{x=0,y=-6},
        {x=12,y=12},{x=-12,y=12},{x=12,y=-12},{x=-12,y=-12},
        {x=18,y=0},{x=0,y=18},{x=-18,y=0},{x=0,y=-18}}) do
        local requested = {x=start.x+offset.x,y=start.y+offset.y,z=start.z}
        local path = must(self.client.World:Path(start,requested))
        if path.is_available and path.is_complete and path.goal and #path.points >= 2 then
            local goal = path.goal.position
            local dx,dy = goal.x-start.x,goal.y-start.y
            local length = math.sqrt(dx*dx+dy*dy)
            local lateral = 0
            for _,waypoint in ipairs(path.points) do
                if length > 0 then
                    lateral = math.max(lateral,math.abs(dx*(waypoint.y-start.y)-dy*(waypoint.x-start.x))/length)
                end
            end
            self:log(string.format("path goal=%s points=%d lateral=%.3f dz=%.3f",
                point(goal),#path.points,lateral,goal.z-start.z))
            if straight == nil and length >= 4 and length <= 8 and lateral < 0.5
                and math.abs(goal.z-start.z) < 0.5 then straight = goal end
            if corner == nil and lateral >= 1 then corner = goal end
            if slope == nil and math.abs(goal.z-start.z) >= 0.75 then slope = goal end
        else
            self:log(string.format("path requested=%s available=%s complete=%s reason=%s",
                point(requested),tostring(path.is_available),tostring(path.is_complete),tostring(path.unavailable_reason)))
        end
    end
    if straight then self:move("straight",straight); self:move("return-straight",start)
    else self:log("INCONCLUSIVE straight prerequisite: no short flat route among bounded candidates") end
    if corner then self:move("corner",corner); self:move("return-corner",start)
    else self:log("INCONCLUSIVE corner prerequisite: no bounded path demonstrates a lateral bend") end
    if slope then self:move("slope",slope); self:move("return-slope",start)
    else self:log("INCONCLUSIVE slope prerequisite: no bounded path changes mesh height by0.75m") end
end

local function collect(trial,job)
    if not trial:stage(job) then return end
    if job.noun == 749013658 then
        trial.phase = "normal-passive-summon"
        trial:log("Fresh Sage deployment at staged terrain starts authored SupportHealerPassiveModifier")
        trial:capture("passive-before")
        trial:wait(5000)
        trial:capture("passive-five-seconds")
    else
        trial:summonSprite()
    end
    trial:log("INCONCLUSIVE typed pet identity: establish real pet birth, owner and lifetime from exact raw traces before classifying follow/height")
    trial:routes()
    trial:capture("final")
    trial:log("terrain_collection_complete=true; raw native pet mapping/coordinates remain independent")
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local jobs = {
        {name="sage-v2",stage=11,level="verdanth_2",slot=1,noun=749013658,
            anchor={x=492.66138,y=55.355206,z=15.087999}},
        {name="sprite-c2",stage=16,level="cryos_2",slot=2,noun=647027626,
            anchor={x=152.87178,y=-220.49792,z=0.088}},
        {name="sprite-c3",stage=10,level="cryos_3",slot=2,noun=647027626,
            anchor={x=585.7016,y=-15.370209,z=10.103357}},
    }
    for _,job in ipairs(jobs) do
        local profile = must(server:CreateProfile({name="terrain-"..job.name,
            hero_nouns={1667741389,749013658,647027626},chain_progression=job.stage-1}))
        local client = must(profile:Launch({client_id="terrain-"..job.name,launch_mode="normal",
            screen_width=1280,screen_height=720,native_ui_scale_percent=100,timeout_ms=90000}))
        must(client:Login())
        must(client.Scene:Wait(scene.Arsenal))
        must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
        must(client.Scene:Set(scene.Navigation))
        must(client.Mission:Enter(job.stage))
        must(client.World:Ready())
        local trial = setmetatable({client=client,hero=job.name,phase="setup"},Trial)
        local isComplete,failure = pcall(collect,trial,job)
        if not isComplete then
            local capture,captureError = client.Diagnostics:Capture("terrain-failure")
            error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
        end
        -- The next owned client is never started until this one has exited.
        check(client:Terminate())
        check(profile:Logout())
    end
    check(scenario.Log("TERRAIN_DRIFT COLLECTION_COMPLETE; first-tier installed terrain only, original replay layout/threat45 not asserted"))
end

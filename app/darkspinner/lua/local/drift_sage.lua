---Build103 Sage Alpha passive helpers: native follow/arrival observation.
---No companion fixture, forced pose, NPC command or active summon bypass.
local must,check = scenario.Must,scenario.Check
local Trial = {}
Trial.__index = Trial

local function point(position)
    if not position then return "unavailable" end
    return string.format("%.5f,%.5f,%.5f",position.x,position.y,position.z)
end

local function distanceXY(a,b)
    local x,y = a.x-b.x,a.y-b.y
    return math.sqrt(x*x+y*y)
end

function Trial:log(message)
    check(scenario.Log("SAGE_FOLLOW t=" .. tostring(scenario.Time()) .. " " .. message))
end

function Trial:pin()
    local world = must(self.client.World:SnapshotLiving())
    local receipt = must(self.client.World:SnapshotNative())
    local native = receipt.gameplay_state
    if world.hero.noun ~= 749013658 or not receipt.is_processed or not native
        or not native.is_available or not native.is_world_active or not native.is_rig_observed or not native.is_rig_ready
        or not native.position or not native.controlled_handle then error("native Sage owner unavailable") end
    self.pin = {pid=self.client.PID,instance=self.client.InstanceID,user=world.user_id,game=world.game_id,
        peer=world.peer_generation,transport=world.transport_generation,zone=world.zone_generation,
        owner=world.hero.object_id,handle=native.controlled_handle}
    self.frame,self.frame_at = native.frame_sequence,scenario.Time()
    self:log("owner=" .. self.pin.owner .. " handle=" .. self.pin.handle .. " pid=" .. self.pin.pid
        .. " instance=" .. self.pin.instance .. " game=" .. self.pin.game .. " peer=" .. self.pin.peer
        .. " transport=" .. self.pin.transport .. " zone=" .. self.pin.zone)
end

function Trial:read()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local receipt = must(self.client.World:SnapshotNative())
    local native,pin = receipt.gameplay_state,self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance
        or process.user_id ~= pin.user or world.pid ~= pin.pid or world.instance_id ~= pin.instance
        or world.user_id ~= pin.user or world.game_id ~= pin.game or world.peer_generation ~= pin.peer
        or world.transport_generation ~= pin.transport or world.zone_generation ~= pin.zone
        or world.hero.object_id ~= pin.owner or world.hero.noun ~= 749013658
        or not receipt.is_processed or receipt.pid ~= pin.pid or receipt.instance_id ~= pin.instance
        or not native or not native.is_available or not native.is_world_active or not native.position
        or native.controlled_handle ~= pin.handle then error("owned Sage process/world/native identity changed") end
    if native.frame_sequence < self.frame then error("native owner frame moved backward") end
    if native.frame_sequence ~= self.frame then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time()-self.frame_at > 2000 then error("native owner frame stopped advancing") end
    self:log("frame=" .. native.frame_sequence .. " native_tick=" .. tostring(receipt.completed_tick_ms)
        .. " server_at=" .. world.captured_at .. " native=" .. point(native.position)
        .. " movement=" .. point(world.hero.movement_position)
        .. " retained=" .. point(world.hero.position))
    return world,native
end

local function isReady(native)
    local gate = native.input_gate
    return gate and gate.is_available and gate.controlled_handle == native.controlled_handle
        and gate.frame_sequence == native.frame_sequence and gate.owner_thread_id == native.owner_thread_id
        and gate.is_client_attribute_cache and gate.hit_point and gate.hit_point > 0
        and gate.immobilized and gate.immobilized <= 0 and gate.rooted and gate.rooted <= 0
        and gate.active_definition == 0 and gate.response_definition == 0 and gate.queued_definition == 0
        and gate.pending_movement_active == 0
end

function Trial:ready()
    local deadline = scenario.Time()+6000
    repeat
        local world,native = self:read()
        if isReady(native) then return world,native end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    error("necessary native input operands unavailable; no input submitted")
end

function Trial:capture(label)
    local capture = must(self.client.Diagnostics:Capture("sage-" .. label))
    if not capture.snapshot or not capture.snapshot.is_complete then error("exact full Sage evidence unavailable") end
    self:log("capture=" .. label .. " request=" .. capture.snapshot.request .. " manifest=" .. capture.manifest_path)
end

function Trial:wait(duration)
    local deadline = scenario.Time()+duration
    repeat self:read(); check(scenario.Sleep(150)) until scenario.Time() >= deadline
end

function Trial:origin(world,native)
    local origin = world.hero.is_movement_available and world.hero.movement_position
    if not origin or distanceXY(origin,native.position) > .75 then
        error("fresh native/sample hero XY prerequisite unavailable; no position correction")
    end
    self:log("planning_mesh=" .. point(origin) .. " actual_native=" .. point(native.position))
    return origin
end

function Trial:path(origin,requested)
    local path = must(self.client.World:Path(origin,requested))
    local goal = path.goal and path.goal.position
    self:log("path_requested=" .. point(requested) .. " goal=" .. point(goal)
        .. " available=" .. tostring(path.is_available) .. " complete=" .. tostring(path.is_complete)
        .. " reason=" .. tostring(path.unavailable_reason))
    if not path.is_available or not path.is_complete or path.is_truncated or not goal
        or distanceXY(goal,requested) > .5 or not path.points or #path.points < 2 then return nil end
    local projection = must(self.client.World:Project(goal)).projection
    if not projection or not projection.is_available or not projection.is_on_screen then return nil end
    return path
end

function Trial:move(label,requested)
    local world,native = self:ready()
    local origin = self:origin(world,native)
    local path = self:path(origin,requested)
    if not path then error("required " .. label .. " complete faithful visible route unavailable") end
    local goal = path.goal.position
    world,native = self:read()
    if not isReady(native) or distanceXY(origin,native.position) > .5 then
        error("native owner/input operands changed during planning; no input submitted")
    end
    self:log("ordinary_move=" .. label .. " goal=" .. point(goal) .. "; necessary operands do not prove admission")
    local receipt = must(self.client.World:Click(goal))
    local input = receipt.gameplay_click
    if not receipt.is_processed or not input or not input.is_press_poll_observed
        or not input.is_release_poll_observed or not input.is_native_ground_query_success
        or not input.chosen_ground_point or input.retained_handle ~= 0 then
        error("ordinary ground input not established; no replay")
    end
    self:log("ground_pick=" .. point(input.chosen_ground_point) .. " retained_handle=" .. input.retained_handle)
    self:capture(label .. "-moving")
    local deadline,isArrived,hasMotion = scenario.Time()+12000,false,false
    repeat
        world,native = self:read()
        local sampled = world.hero.is_movement_available and world.hero.movement_position
        if distanceXY(native.position,origin) > 1 then hasMotion = true end
        if sampled and distanceXY(native.position,goal) <= .75 and distanceXY(sampled,goal) <= .75 then
            isArrived = true
            break
        end
        check(scenario.Sleep(150))
    until scenario.Time() >= deadline
    if not isArrived or not hasMotion then error("actual native/sample owner motion and arrival not established") end
    self:wait(3500)
    self:capture(label .. "-settled")
    self:log("owner_arrival=" .. label .. "; helper arrival/2.5m boundary requires independently mapped raw native traces")
end

function Trial:routes()
    local world,native = self:ready()
    local start = self:origin(world,native)
    local straight,corner
    for _,offset in ipairs({{x=6,y=0},{x=0,y=6},{x=-6,y=0},{x=0,y=-6},
        {x=8,y=0},{x=0,y=8},{x=-8,y=0},{x=0,y=-8},
        {x=8,y=8},{x=-8,y=8},{x=8,y=-8},{x=-8,y=-8}}) do
        local path = self:path(start,{x=start.x+offset.x,y=start.y+offset.y,z=start.z})
        if path then
            local goal = path.goal.position
            local length = distanceXY(start,goal)
            local dx,dy,lateral = goal.x-start.x,goal.y-start.y,0
            for _,position in ipairs(path.points) do
                if length > 0 then
                    lateral = math.max(lateral,math.abs(dx*(position.y-start.y)-dy*(position.x-start.x))/length)
                end
            end
            self:log("route_length=" .. length .. " lateral=" .. lateral .. " points=" .. #path.points)
            if not straight and length >= 5.99 and length <= 8.01 and lateral < .5 then straight=goal end
            if not corner and length >= 6 and length <= 18 and lateral >= 1 then corner=goal end
        end
    end
    if not straight then error("required6–8m straight route prerequisite unavailable") end
    self:move("straight",straight)
    self:move("return",start)
    if corner then self:move("corner",corner)
    else self:log("INCONCLUSIVE optional corner: no bounded complete visible bend") end
end

function Trial:run()
    must(self.client:Login())
    must(self.client.Scene:Wait(scene.Arsenal))
    local receipt = must(self.client.World:Configure({run_seed_hex="19919",is_ambient_population_suppressed=true}))
    if receipt.run_seed_hex ~= "0x0000000000019919" or not receipt.is_ambient_population_suppressed
        or receipt.pid ~= self.client.PID or receipt.instance_id ~= self.client.InstanceID then
        error("exact owned Sage seed/policy receipt unavailable")
    end
    must(self.client.Scene:Set(scene.Navigation))
    must(self.client.Mission:Enter(1))
    must(self.client.World:Ready())
    self:pin()
    self:log("real Sage passive deployment; authored maximum2 helpers; no typed companion collection; establish both lifetimes/owners from full raw evidence")
    self:capture("passive-birth")
    self:wait(3500)
    self:capture("passive-ready")
    self:routes()
    self:log("COLLECTION_COMPLETE; native helper steering/arrival must be correlated, no server forecast pass")
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-sage",hero_nouns={749013658,647027626,1667741389},chain_progression=1}))
    local client = must(profile:Launch({client_id="drift-sage",launch_mode="normal",
        screen_width=1280,screen_height=720,native_ui_scale_percent=100,timeout_ms=90000}))
    local trial = setmetatable({client=client},Trial)
    local isComplete,failure = pcall(Trial.run,trial)
    if not isComplete then
        local capture,captureError = client.Diagnostics:Capture("sage-failure")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
end

---Build-103 NPC path/stop evidence for #233; successful collection is not a drift pass.
local must, check = scenario.Must, scenario.Check
local Probe = {}
Probe.__index = Probe

local function point(point)
    if point == nil then return "unavailable" end
    return string.format("%.5f,%.5f,%.5f", point.x, point.y, point.z)
end

local function distance(a, b)
    local x, y, z = a.x-b.x, a.y-b.y, a.z-b.z
    return math.sqrt(x*x+y*y+z*z)
end

function Probe:log(message)
    check(scenario.Log(string.format("NPC_DRIFT t=%.3f object=%d phase=%s %s",
        scenario.Time(), self.npc.ObjectID, self.phase, message)))
end

function Probe:sample()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local native = must(self.client.World:SnapshotNative())
    local actor = must(self.npc:Snapshot())
    local frame = native.gameplay_state
    local pin = self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.user_id ~= pin.user_id
        or world.pid ~= pin.pid or world.instance_id ~= pin.instance_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation or world.hero.object_id ~= pin.hero_id
        or not actor.is_available or actor.pid ~= pin.pid or actor.instance_id ~= pin.instance_id
        or actor.identity.user_id ~= pin.user_id or actor.identity.object_id ~= self.npc.ObjectID
        or actor.identity.game_id ~= pin.game_id or actor.identity.peer_generation ~= pin.peer_generation
        or actor.identity.transport_generation ~= pin.transport_generation
        or actor.identity.zone_generation ~= pin.zone_generation
        or not native.is_processed or native.pid ~= pin.pid or native.instance_id ~= pin.instance_id
        or frame == nil or not frame.is_available or not frame.is_world_active
        or frame.controlled_handle ~= pin.controlled_handle or frame.position == nil then
        error("owned process/world/hero identity or fresh native observation changed")
    end
    if self.last_frame ~= nil and frame.frame_sequence < self.last_frame then
        error("native gameplay frame sequence moved backward")
    end
    if self.last_frame ~= frame.frame_sequence then
        self.last_frame, self.last_frame_at = frame.frame_sequence, scenario.Time()
    elseif scenario.Time()-self.last_frame_at > 1500 then
        error("native gameplay frame did not advance for 1500ms")
    end
    self:log(string.format("server_at=%s frame=%d native_tick=%d hero_server=%s hero_native=%s npc_server=%s hp=%.3f ai=%s action=%d",
        world.captured_at, frame.frame_sequence, native.completed_tick_ms, point(world.hero.position),
        point(frame.position), point(actor.position), world.hero.hit_point,
        tostring(actor.is_ai_enabled), actor.action_generation))
    return actor, world
end

function Probe:capture(label)
    self:sample()
    local report = must(self.client.Diagnostics:Capture(self.label .. "-" .. label))
    self:log("capture=" .. report.manifest_path .. " complete=" .. tostring(report.is_complete))
end

function Probe:move()
    local receipt, err = self.npc:Move(self.destination)
    self.is_move_finished = true
    if receipt ~= nil then
        self:log(string.format("move_request=%s accepted=%s completed=%s state=%s requested=%s projected=%s failure=%s",
            receipt.request_id, tostring(receipt.is_accepted), tostring(receipt.is_completed), receipt.state,
            point(receipt.requested_destination), point(receipt.projected_destination), tostring(receipt.failure)))
    end
    if err ~= nil then return err end
    if receipt == nil or not receipt.is_completed or receipt.projected_destination == nil then
        return "movement did not reach its observed server completion; no replay"
    end
    return nil
end

function Probe:observeMove()
    local deadline = scenario.Time() + 20000
    local nextCapture = scenario.Time() + 350
    while not self.is_move_finished and scenario.Time() < deadline do
        self:sample()
        if scenario.Time() >= nextCapture then
            self:capture(self.phase .. "-moving")
            nextCapture = deadline + 1 -- One bounded in-motion bundle; continuous trace owns intermediate samples.
        end
        check(scenario.Sleep(100))
    end
    return nil
end

function Probe:route(phase, destination)
    self.phase, self.destination, self.is_move_finished = phase, destination, false
    self:log("requested=" .. point(destination))
    self:capture(phase .. "-before")
    local err = scenario.Parallel({
        movement = function() return self:move() end,
        observation = function() return self:observeMove() end,
    })
    -- Preserve the partial producer, native trace and screenshot before surfacing an error.
    self:capture(phase .. "-arrival")
    check(err)
    check(scenario.Sleep(1800))
    self:capture(phase .. "-settled")
end

function Probe:geometry()
    local actor = self:sample()
    local bend, slope
    for _, offset in ipairs({{x=14,y=0}, {x=0,y=14}, {x=-14,y=0}, {x=0,y=-14},
        {x=12,y=12}, {x=-12,y=12}, {x=12,y=-12}, {x=-12,y=-12}}) do
        local requested = {x=actor.position.x+offset.x, y=actor.position.y+offset.y, z=actor.position.z}
        local path = must(self.client.World:Path(actor.position, requested))
        self:log(string.format("path requested=%s available=%s complete=%s points=%d projected=%s",
            point(requested), tostring(path.is_available), tostring(path.is_complete), path.point_total,
            point(path.goal and path.goal.position)))
        if path.is_available and path.is_complete and path.goal ~= nil then
            if slope == nil and math.abs(path.goal.position.z-actor.position.z) >= 0.75 then
                slope = path.goal.position
            end
            if bend == nil and #path.points >= 3 then
                local start, goal = path.points[1], path.points[#path.points]
                local dx, dy = goal.x-start.x, goal.y-start.y
                local length = math.sqrt(dx*dx+dy*dy)
                for _, waypoint in ipairs(path.points) do
                    if length > 0 and math.abs(dx*(waypoint.y-start.y)-dy*(waypoint.x-start.x))/length > 1 then
                        bend = goal
                    end
                end
            end
        end
    end
    -- This read-only path uses hero footprint, not the NPC's. Move retains the actual NPC projection.
    if bend ~= nil then self:route("bend", bend)
    else self:log("INCONCLUSIVE bend prerequisite: no bounded candidate has a demonstrated lateral bend") end
    if slope ~= nil then self:route("slope", slope)
    else self:log("INCONCLUSIVE slope prerequisite: no bounded candidate changes mesh height by 0.75m") end
end

function Probe:autonomous()
    self.phase = "autonomous"
    local initial, before = self:sample()
    self:capture("ai-before")
    local receipt = must(self.npc:SetAI(true))
    self:log("ai_request=" .. receipt.request_id)
    local deadline, hasMoved, hasDamage = scenario.Time()+10000, false, false
    while scenario.Time() < deadline do
        local actor, world = self:sample()
        hasMoved = hasMoved or distance(actor.position, initial.position) >= 0.5
        hasDamage = hasDamage or world.hero.hit_point < before.hero.hit_point
        if hasDamage then break end
        check(scenario.Sleep(150))
    end
    self:capture("ai-attack-stop")
    self:log(string.format("autonomous_server_movement=%s hero_damage=%s; native approach/stop requires trace correlation",
        tostring(hasMoved), tostring(hasDamage)))
    receipt = must(self.npc:SetAI(false))
    self:log("ai_stop_request=" .. receipt.request_id)
    check(scenario.Sleep(2000))
    self:capture("ai-settled")
    if not hasDamage then self:log("INCONCLUSIVE autonomous attack: no observed hero damage within ten seconds") end
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-npc",
        hero_nouns={1667741389,3618328019,749013658}, chain_progression=1}))
    local client = must(profile:Launch({client_id="drift-npc", launch_mode="normal", timeout_ms=90000}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729, is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    local world = must(client.World:Ready())
    check(client:SetTimeout(20000))
    local native = must(client.World:SnapshotNative()).gameplay_state
    if native == nil or not native.is_available or native.controlled_handle == nil then
        error("native controlled hero unavailable before trial")
    end
    local pin = {pid=client.PID, instance_id=client.InstanceID, user_id=world.user_id, game_id=world.game_id,
        peer_generation=world.peer_generation, transport_generation=world.transport_generation,
        zone_generation=world.zone_generation, hero_id=world.hero.object_id, controlled_handle=native.controlled_handle}
    must(client.World:RestoreHero({maximum_hit_point=1000000, hit_point=1000000}))
    local nouns = {"CryosBasicLightningMelee_2.Noun", "VerdanthBasicSkeet_2.Noun", "VerdanthBasicMelee_2.Noun"}
    for index, noun in ipairs(nouns) do
        local npc = must(client.World:SpawnControlledNPC(noun))
        local probe = setmetatable({client=client, npc=npc, pin=pin, phase="baseline", label="npc"..index}, Probe)
        probe:log("noun=" .. noun .. " client_build=103 target; original_report_npc=" .. ({35,74,269})[index])
        local actor = probe:sample()
        if actor.is_ai_enabled or actor.is_dead then error("controlled NPC was not admitted living and AI-off") end
        probe:capture("stationary")
        check(scenario.Sleep(1000))
        probe:route("short", {x=actor.position.x, y=actor.position.y+6, z=actor.position.z})
        probe:geometry()
        probe:autonomous()
        probe.phase = "retire"
        local retired = must(npc:Retire())
        probe:log("retire_request=" .. retired.request_id .. " completed=" .. tostring(retired.is_completed))
    end
    check(scenario.Log("NPC_DRIFT COLLECTION_COMPLETE; correlate build103 object_probe/mapping/locomotion traces per ID and sample time; native NPC arrival and discrepancy outcome are not asserted by this script"))
end

---#235 ZIP35798301: native Goliath Gamma Shockwave, observational arc/range probe.
---One cast, one required near victim and optional far/rear controls. No nominal boundary pass is inferred.
local must,check = scenario.Must,scenario.Check
local Trial = {}
Trial.__index = Trial
local heroNoun,abilityID = 171910024,474392318
local victimNoun = "CitadelBasicGunner.Noun"

local function point(p)
    return p and string.format("%.5f,%.5f,%.5f",p.x,p.y,p.z) or "unavailable"
end

local function distance(a,b)
    local dx,dy = a.x-b.x,a.y-b.y
    return math.sqrt(dx*dx+dy*dy)
end

function Trial:log(message)
    check(scenario.Log(string.format("SHOCKWAVE t=%.3f %s",scenario.Time(),message)))
end

function Trial:read()
    local process = must(self.client:Snapshot())
    local world = must(self.client.World:SnapshotLiving())
    local receipt = must(self.client.World:SnapshotNative())
    local native,pin = receipt.gameplay_state,self.pin
    if not process.is_running or process.pid ~= pin.pid or process.instance_id ~= pin.instance_id
        or process.user_id ~= pin.user_id or world.pid ~= pin.pid or world.instance_id ~= pin.instance_id
        or world.user_id ~= pin.user_id or world.game_id ~= pin.game_id
        or world.peer_generation ~= pin.peer_generation or world.transport_generation ~= pin.transport_generation
        or world.zone_generation ~= pin.zone_generation or world.hero.object_id ~= pin.hero_id
        or world.hero.noun ~= heroNoun or not receipt.is_processed or receipt.pid ~= pin.pid
        or receipt.instance_id ~= pin.instance_id or not native or not native.is_available
        or not native.is_world_active or not native.is_rig_ready or not native.position
        or native.controlled_handle ~= pin.handle then
        error("Shockwave owned process/hero/native lifetime unavailable; no replay")
    end
    if self.frame and native.frame_sequence < self.frame then error("native frame regressed") end
    if self.frame ~= native.frame_sequence then self.frame_at = scenario.Time() end
    self.frame = native.frame_sequence
    if scenario.Time()-self.frame_at > 2000 then error("native frame stopped advancing") end
    self:log("server_at=" .. world.captured_at .. " frame=" .. native.frame_sequence
        .. " hero_native=" .. point(native.position) .. " hero_committed=" .. point(world.hero.position)
        .. " hero_sampled=" .. point(world.hero.is_movement_available and world.hero.movement_position or nil))
    for _,victim in ipairs(self.victims) do
        local actor = must(victim.handle:Snapshot())
        if not actor.is_available or actor.is_ai_enabled or actor.pid ~= pin.pid
            or actor.instance_id ~= pin.instance_id or actor.identity.object_id ~= victim.handle.ObjectID
            or actor.identity.user_id ~= pin.user_id or actor.identity.game_id ~= pin.game_id
            or actor.identity.peer_generation ~= pin.peer_generation
            or actor.identity.transport_generation ~= pin.transport_generation
            or actor.identity.zone_generation ~= pin.zone_generation then
            error("Shockwave exact controlled victim identity changed")
        end
        victim.latest = actor
        self:log("victim=" .. victim.label .. " object=" .. victim.handle.ObjectID .. " server="
            .. point(actor.position) .. " hp=" .. actor.hit_point .. " dead=" .. tostring(actor.is_dead))
    end
    return world,native
end

function Trial:capture(label)
    self:read()
    local capture = must(self.client.Diagnostics:Capture("shockwave-" .. label))
    if not capture.snapshot or not capture.snapshot.is_complete then error("Shockwave raw snapshot incomplete") end
    self:log("capture=" .. label .. " manifest=" .. capture.manifest_path .. " request=" .. capture.snapshot.request
        .. " state_at=" .. capture.snapshot.state_captured_at)
end

function Trial:waitInputGates()
    local deadline,last = scenario.Time()+10000,nil
    repeat
        local world,native = self:read()
        local gate = native.input_gate
        local summary = gate and string.format("available=%s mode=%s cache=%s hp=%s immobilized=%s rooted=%s active=%s response=%s queued=%s pending=%s sent=%s modifier_present=%s sample_tick=%s",
            tostring(gate.is_available),tostring(gate.context_mode),tostring(gate.is_client_attribute_cache),
            tostring(gate.hit_point),tostring(gate.immobilized),tostring(gate.rooted),
            tostring(gate.active_definition),tostring(gate.response_definition),tostring(gate.queued_definition),
            tostring(gate.pending_movement_active),tostring(gate.pending_movement_sent),
            tostring(gate.is_modifier_component_present),tostring(gate.sampled_tick_ms)) or "optional observation unavailable"
        if summary ~= last then self:log("input_operands " .. summary); last=summary end
        if gate and gate.is_available and gate.controlled_handle == native.controlled_handle
            and gate.frame_sequence == native.frame_sequence and gate.owner_thread_id == native.owner_thread_id
            and gate.is_client_attribute_cache and gate.hit_point and gate.hit_point > 0
            and gate.immobilized and gate.immobilized <= 0 and gate.rooted and gate.rooted <= 0
            and gate.active_definition == 0 and gate.response_definition == 0 and gate.queued_definition == 0
            and gate.pending_movement_active == 0 then
            self:log("necessary_input_gates_observed_clear=true; modifier admission remains unobserved; actual movement must follow")
            return world,native
        end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    error("unsupported prerequisite: necessary native input gates not observed clear; no input submitted")
end

function Trial:pathGoal(origin,requested)
    local path = must(self.client.World:Path(origin,requested))
    if path.is_available and path.is_complete and not path.is_truncated and path.goal
        and distance(path.goal.position,requested) < .35 then return path.goal.position end
end

function Trial:polarGoal(origin,axis,ranges,angles,label)
    for _,range in ipairs(ranges) do
        for _,angle in ipairs(angles) do
            local rad = angle*math.pi/180
            local dx = axis.x*math.cos(rad)-axis.y*math.sin(rad)
            local dy = axis.x*math.sin(rad)+axis.y*math.cos(rad)
            local requested = {x=origin.x+dx*range,y=origin.y+dy*range,z=origin.z}
            local goal = self:pathGoal(origin,requested)
            if goal then
                return {label=label,goal=goal,range=range,angle=angle}
            end
        end
    end
end

function Trial:geometry(origin)
    -- Read-only finite search before the first input/spawn. These are HERO-layer
    -- paths, not proof of a victim's installed footprint/layer or native pose.
    for _,axis in ipairs({{x=1,y=0},{x=0,y=1},{x=-1,y=0},{x=0,y=-1}}) do
        local requested = {x=origin.x+axis.x*8,y=origin.y+axis.y*8,z=origin.z}
        local goal = self:pathGoal(origin,requested)
        if goal then
            local projection = must(self.client.World:Project(goal)).projection
            if projection and projection.is_available and projection.is_on_screen then
                local travel = distance(origin,goal)
                local forward = {x=(goal.x-origin.x)/travel,y=(goal.y-origin.y)/travel}
                local near = self:polarGoal(goal,forward,{4.5,3.5},{0,30,-30,60,-60},"nominal-front-near")
                if near then
                    local specs = {near}
                    local far = self:polarGoal(goal,forward,{11},{0,30,-30,60,-60},"nominal-front-far")
                    local rear = self:polarGoal(goal,forward,{4.5},{180,150,-150,120,-120},"nominal-rear-near")
                    if far then specs[#specs+1]=far else self:log("optional_far_geometry=unsupported") end
                    if rear then specs[#specs+1]=rear else self:log("optional_rear_geometry=unsupported") end
                    self:log("geometry_preflight=hero_layer_only hero_goal=" .. point(goal)
                        .. " near_goal=" .. point(near.goal) .. " controls=" .. #specs
                        .. "; exact NPC layer/actual birth and cast-facing remain independent evidence")
                    return {axis=forward,goal=goal,specs=specs}
                end
            end
        end
    end
    error("unsupported prerequisite: no bounded complete facing route with near-front geometry; no input/spawn submitted")
end

function Trial:placeVictim(spec,isRequired)
    local handle,spawnError = self.client.World:SpawnControlledNPC(victimNoun)
    if not handle then
        self:log("victim_spawn_unsupported=" .. spec.label .. " error=" .. tostring(spawnError))
        if isRequired then error("unsupported prerequisite: required near victim spawn failed; no cast") end
        return
    end
    local born = must(handle:Snapshot())
    self:log("victim_birth=" .. spec.label .. " object=" .. handle.ObjectID .. " server=" .. point(born.position)
        .. "; spawn may use committed hero position, not sampled post-walk pose")
    local destination = spec.goal
    local command,moveError = handle:Move(destination)
    if not command or not command.is_completed or not command.is_response_committed
        or not command.is_projected_destination_available or not command.projected_destination
        or distance(command.projected_destination,destination) > .75 then
        self:log("victim_move_unsupported=" .. spec.label .. " object=" .. handle.ObjectID
            .. " requested=" .. point(destination) .. " error=" .. tostring(moveError)
            .. "; no move/input retry; hero-layer preflight did not certify NPC layer")
        if isRequired then error("unsupported prerequisite: required near victim NPC-layer move failed; no cast") end
        must(handle:Retire())
        return
    end
    local victim = {handle=handle,label=spec.label}
    self.victims[#self.victims+1] = victim
    self:read()
    if victim.latest.is_dead or victim.latest.hit_point <= 0 then error("victim died before Shockwave") end
    victim.before_hp = victim.latest.hit_point
    self:log("victim_move=" .. victim.label .. " requested=" .. point(destination)
        .. " projected=" .. point(command.projected_destination) .. " polar_range=" .. spec.range
        .. " polar_degrees=" .. spec.angle .. "; native arrival remains raw evidence")
end

function Trial:stage()
    local world,native = self:waitInputGates()
    if not world.hero.is_movement_available or not world.hero.movement_position
        or distance(world.hero.movement_position,native.position) > .75 then
        error("unsupported prerequisite: native/sample hero XY disagreement")
    end
    local origin = world.hero.movement_position
    local selected = self:geometry(origin)
    world,native = self:waitInputGates()
    if not world.hero.is_movement_available or distance(world.hero.movement_position,origin) > .5
        or distance(native.position,origin) > .75 then error("hero changed while preparing first walk; no input submitted") end
    local click = must(self.client.World:Click(selected.goal))
    local input = click.gameplay_click
    self:log("stage_ground_input requested=" .. point(selected.goal)
        .. " retained_handle=" .. tostring(input and input.retained_handle)
        .. " hero_handle=" .. native.controlled_handle
        .. " ground_success=" .. tostring(input and input.is_native_ground_query_success)
        .. " ray=" .. point(input and input.ray_point)
        .. " chosen=" .. point(input and input.chosen_ground_point))
    if not click.is_processed or not input or not input.is_press_poll_observed
        or not input.is_release_poll_observed then error("hero walking edge unknown; no replay") end
    if input.retained_handle == native.controlled_handle or not input.is_native_ground_query_success
        or not input.chosen_ground_point or distance(input.chosen_ground_point,native.position) < 6 then
        error("unsupported prerequisite: ordinary walk did not pick clear distant ground; no replay")
    end
    local deadline,isArrived = scenario.Time()+7000,false
    repeat
        world,native = self:read()
        if world.hero.is_movement_available and distance(world.hero.movement_position,selected.goal) <= .5
            and distance(native.position,selected.goal) <= .5 then isArrived=true; break end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    if not isArrived then error("unsupported prerequisite: native facing-walk arrival unobserved; no replay") end
    self.axis = selected.axis
    self:log("normal_walk_arrival=true; intended_forward=" .. self.axis.x .. "," .. self.axis.y
        .. "; actual cast facing/quaternion and installed footprints require raw native/server comparison")
    for index,spec in ipairs(selected.specs) do
        self:placeVictim(spec,index == 1)
    end
    check(scenario.Sleep(500))
end

function Trial:cast()
    local world,native = self:read()
    local window = must(self.client.UI:InspectWindow()).window
    local aim = self.victims[1].latest.position
    aim = {x=aim.x,y=aim.y,z=aim.z+1.5}
    local projection = must(self.client.World:Project(aim)).projection
    if not window or window.width ~= 1280 or window.height ~= 720
        or not projection or not projection.is_available or not projection.is_on_screen then
        error("unsupported prerequisite: verified native SpecialTwo hotbar/aim unavailable")
    end
    local previous = world.ability and world.ability.last_dispatch and world.ability.last_dispatch.revision or 0
    self:log("native_input_begin ability=474392318 slot=special_two previous_revision=" .. previous
        .. " intended_target=" .. self.victims[1].handle.ObjectID .. " frame=" .. native.frame_sequence)
    local button = must(self.client.UI:Click(575,655))
    if not button.is_processed then error("SpecialTwo hotbar edge unknown; no replay") end
    check(scenario.Sleep(300))
    local receipt = must(self.client.World:Click(aim))
    if not receipt.is_processed or not receipt.gameplay_click
        or not receipt.gameplay_click.is_press_poll_observed or not receipt.gameplay_click.is_release_poll_observed then
        error("Shockwave ordinary input polls unavailable; no replay")
    end
    self:log("native_input_submitted retained_handle=" .. tostring(receipt.gameplay_click.retained_handle)
        .. "; native admission and semantic dispatch alone do not prove hit or range")
    local deadline,isObserved = scenario.Time()+6000,false
    repeat
        world,native = self:read()
        local dispatch = world.ability and world.ability.last_dispatch
        if dispatch and dispatch.revision > previous then
            if dispatch.revision ~= previous+1 or dispatch.actor_object_id ~= self.pin.hero_id
                or dispatch.ability_id ~= abilityID or dispatch.ability_asset ~= "EnergySentinelSupport"
                or dispatch.slot ~= "special_two" then error("unexpected semantic dispatch; no replay") end
            isObserved=true
            self:log("exact_dispatch revision=" .. dispatch.revision .. " at=" .. dispatch.at
                .. " actual_target=" .. dispatch.target_object_id)
            break
        end
        check(scenario.Sleep(125))
    until scenario.Time() >= deadline
    if not isObserved then error("Shockwave dispatch unobserved; no replay") end
end

function Trial:run()
    self:stage()
    self:capture("before")
    self:cast()
    check(scenario.Sleep(1800))
    self:capture("after-impact")
    check(scenario.Sleep(4500))
    self:read()
    for _,victim in ipairs(self.victims) do
        self:log("observed_hp_delta victim=" .. victim.label .. " object=" .. victim.handle.ObjectID
            .. " delta=" .. tostring(victim.latest.hit_point-victim.before_hp))
    end
    self:capture("settled")
    self:log("COLLECTION_COMPLETE; authored6m/180degree arc; classify native mapped roots, actual cast facing/footprints and0xBA/HP together; nominal victim labels are not boundary proofs")
    for _,victim in ipairs(self.victims) do must(victim.handle:Retire()) end
end

return function()
    check(scenario.RequireAPI(1))
    local server = must(scenario.StartServer({}))
    local profile = must(server:CreateProfile({name="drift-shockwave",hero_nouns={heroNoun,185979955,117394854},chain_progression=1}))
    local client = must(profile:Launch({client_id="drift-shockwave",launch_mode="normal",timeout_ms=90000}))
    must(client:Login())
    must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation))
    must(client.Mission:Enter(1))
    local world = must(client.World:Ready())
    local native = must(client.World:SnapshotNative()).gameplay_state
    if not native or not native.position or not native.controlled_handle or world.hero.noun ~= heroNoun then
        error("initial Goliath Gamma native actor prerequisite unavailable")
    end
    must(client.World:RestoreHero({maximum_hit_point=1000000,hit_point=1000000,mana_point=world.hero.maximum_mana_point}))
    local trial = setmetatable({client=client,victims={},pin={pid=client.PID,instance_id=client.InstanceID,
        user_id=world.user_id,game_id=world.game_id,peer_generation=world.peer_generation,
        transport_generation=world.transport_generation,zone_generation=world.zone_generation,
        hero_id=world.hero.object_id,handle=native.controlled_handle}},Trial)
    local isComplete,failure = pcall(Trial.run,trial)
    if not isComplete then
        local capture,captureError = client.Diagnostics:Capture("shockwave-failed")
        error(tostring(failure) .. "; evidence=" .. tostring(capture and capture.manifest_path or captureError))
    end
end

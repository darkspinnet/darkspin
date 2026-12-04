---#190 ZIP34516935 late Pulsar pursuit turn, Scaldron1 ordinary first-tier baseline.
---One initial hero fixture only. Original replay/layout/timeline is not reconstructed.
local must,check=scenario.Must,scenario.Check
local Trial={};Trial.__index=Trial
local noun="VerdanthSpecialThree_Captain_3.Noun"
local fixture={x=1061.469604,y=-505.576721,z=5.33639097}
local captainAnchor={x=1066.469604,y=-505.576721,z=5.33639097}
local southeast={x=1075.027710,y=-521.061707,z=5.33760977}
local west={x=1058.655518,y=-520.467712,z=5.33799887}
local function point(p) return p and string.format("%.6f,%.6f,%.6f",p.x,p.y,p.z) or "unavailable" end
local function distance(a,b) local x,y=a.x-b.x,a.y-b.y return math.sqrt(x*x+y*y) end
function Trial:log(message) check(scenario.Log("PULSAR_TURN t=" .. scenario.Time() .. " " .. message)) end

function Trial:read()
    local process=must(self.client:Snapshot())
    local world=must(self.client.World:SnapshotLiving())
    local receipt=must(self.client.World:SnapshotNative())
    local native,pin=receipt.gameplay_state,self.pin
    if not process.is_running or process.pid~=pin.pid or process.instance_id~=pin.instance
        or world.pid~=pin.pid or world.instance_id~=pin.instance or world.user_id~=pin.user
        or world.game_id~=pin.game or world.peer_generation~=pin.peer
        or world.transport_generation~=pin.transport or world.zone_generation~=pin.zone
        or world.hero.object_id~=pin.hero or world.hero.noun~=pin.noun
        or not receipt.is_processed or receipt.pid~=pin.pid or receipt.instance_id~=pin.instance
        or not native or not native.is_available or not native.is_world_active
        or not native.position or native.controlled_handle~=pin.handle then error("owned hero/native epoch changed") end
    local actor
    for _,candidate in ipairs(world.npcs) do
        if candidate.object_id==self.objectID then actor=candidate;break end
    end
    if self.objectID and (not actor or actor.noun:lower()~=noun:lower() or actor.is_dead or not actor.is_published) then
        error("exact Pulsar lifetime unavailable; truncated=" .. tostring(world.is_npc_truncated))
    end
    self:log("server_at=" .. world.captured_at .. " native_tick=" .. tostring(receipt.completed_tick_ms)
        .. " frame=" .. native.frame_sequence .. " hero=" .. pin.hero .. " handle=" .. pin.handle
        .. " native=" .. point(native.position) .. " sampled=" .. point(world.hero.movement_position)
        .. " captain=" .. tostring(self.objectID) .. " server_position=" .. point(actor and actor.position)
        .. " hp=" .. world.hero.hit_point)
    return world,native,actor
end

function Trial:capture(label)
    self:read()
    local report=must(self.client.Diagnostics:Capture("pulsar-turn-" .. label))
    if not report.snapshot or not report.snapshot.is_complete then error("complete raw server/native capture unavailable") end
    self:log("capture=" .. label .. " request=" .. report.snapshot.request .. " manifest=" .. report.manifest_path)
end

function Trial:path(start,requested,label)
    local path=must(self.client.World:Path(start,requested))
    local goal=path.goal and path.goal.position
    if not path.is_available or not path.is_complete or path.is_truncated or not goal
        or distance(goal,requested)>.75 or not path.points or #path.points<2 then
        error("unsupported reported-region geometry " .. label .. "; no unrelated projection")
    end
    local dx,dy=goal.x-start.x,goal.y-start.y
    local direct=distance(start,goal)
    local length,bend=0,0
    for index,p in ipairs(path.points) do
        if index>1 then length=length+distance(p,path.points[index-1]) end
        if direct>0 then bend=math.max(bend,math.abs(dx*(p.y-start.y)-dy*(p.x-start.x))/direct) end
        self:log("path=" .. label .. " point=" .. index .. " position=" .. point(p))
    end
    self:log("path=" .. label .. " layer=" .. tostring(path.plan_layer) .. " length=" .. length
        .. " bend=" .. bend .. " requested=" .. point(requested) .. " projected=" .. point(goal))
    return path
end

local function inputReady(n)
    local g=n.input_gate
    return g and g.is_available and g.controlled_handle==n.controlled_handle
        and g.frame_sequence==n.frame_sequence and g.owner_thread_id==n.owner_thread_id
        and g.is_client_attribute_cache and g.hit_point and g.hit_point>0
        and g.immobilized and g.immobilized<=0 and g.rooted and g.rooted<=0
        and g.active_definition==0 and g.response_definition==0 and g.queued_definition==0
        and g.pending_movement_active==0
end

function Trial:ready()
    local deadline=scenario.Time()+6000
    repeat
        local world,native=self:read()
        if inputReady(native) then return world,native end
        check(scenario.Sleep(150))
    until scenario.Time()>=deadline
    error("unsupported necessary native input operands; no input submitted")
end

function Trial:stage()
    local catalog=must(self.client.World:NPCCatalog())
    local mission=must(self.client.Mission:SnapshotMission()).state
    if catalog.level:lower()~="scaldron_1" or mission.is_replay or mission.is_replay_randomized then
        error("unsupported mission22 Scaldron1 ordinary terrain prerequisite")
    end
    local localPath=self:path(fixture,{x=fixture.x+.05,y=fixture.y,z=fixture.z},"fixture-local")
    local anchor=localPath.start and localPath.start.position
    if not anchor or distance(anchor,fixture)>.75 then error("unsupported fixture source projection") end
    local first=self:path(anchor,southeast,"southeast-preflight")
    self:path(first.goal.position,west,"west-preflight")
    self:capture("before-fixture")
    self:log("ONE_SETUP_PLACE_HERO requested=" .. point(anchor)
        .. "; expected captainX+5=" .. point(captainAnchor) .. "; original captain6806437 region, not original hero timing/layout")
    must(self.client.World:PlaceHero(anchor))
    local deadline=scenario.Time()+7000
    repeat
        local world,native=self:read()
        if world.hero.is_movement_available and world.hero.movement_position
            and distance(native.position,anchor)<=.75 and distance(world.hero.movement_position,anchor)<=.75 then
            self:log("fixture_native_sampled_xy_confirmed=true native=" .. point(native.position)
                .. " sampled=" .. point(world.hero.movement_position) .. "; independent nativeZ retained")
            return
        end
        check(scenario.Sleep(150))
    until scenario.Time()>=deadline
    error("unsupported fixture actual native arrival; no placement replay")
end

function Trial:walk(requested,label)
    local world,native=self:ready()
    -- Drive real native input from its observed pose. Server route disagreement
    -- is evidence to retain, not a prerequisite that suppresses the next turn.
    local start=native.position
    local path=self:path(start,requested,label)
    local goal=path.goal.position
    local projection=must(self.client.World:Project(goal)).projection
    if not projection or not projection.is_available or not projection.is_on_screen then
        error("unsupported reported goal visibility " .. label .. "; no substitute input")
    end
    world,native=self:read()
    if not inputReady(native) or distance(start,native.position)>.75 then error("input prerequisites changed; no input submitted") end
    self:log("ordinary_walk=" .. label .. " requested=" .. point(requested) .. " projected=" .. point(goal))
    local receipt=must(self.client.World:Click(goal))
    local click=receipt.gameplay_click
    if not receipt.is_processed or not click or not click.is_press_poll_observed or not click.is_release_poll_observed
        or not click.is_native_ground_query_success or click.retained_handle~=0 then error("native ground input unknown; no replay") end
    local nativeGoal=click.chosen_ground_point
    if not nativeGoal or distance(nativeGoal,goal)>1.5 then error("native ground query left the reported region; no replay") end
    self:log("native_chosen_goal=" .. point(nativeGoal) .. "; projected request=" .. point(goal))
    local deadline=scenario.Time()+14000
    local moved=false
    repeat
        world,native=self:read()
        moved=moved or distance(native.position,start)>3
        if moved and distance(native.position,nativeGoal)<=.75 then
            self:log("ordinary_arrival=" .. label .. "; actual native XY confirmed; server_sample="
                .. point(world.hero.is_movement_available and world.hero.movement_position or nil))
            return
        end
        check(scenario.Sleep(150))
    until scenario.Time()>=deadline
    error("unsupported reported route actual arrival " .. label .. "; Puller interruption retained, no input replay")
end

function Trial:collect()
    self:stage()
    local spawn=must(self.client.World:Spawn(noun))
    if not spawn.object_id or spawn.object_id==0 or not spawn.is_published or not spawn.is_ai_enabled
        or spawn.pid~=self.pin.pid or spawn.instance_id~=self.pin.instance or spawn.game_id~=self.pin.game
        or spawn.peer_generation~=self.pin.peer or spawn.transport_generation~=self.pin.transport
        or spawn.zone_generation~=self.pin.zone then error("normal captain birth identity unavailable; no replay") end
    self.objectID=spawn.object_id
    local world,native,actor=self:read()
    self:log("spawn_request=" .. spawn.request_id .. " object=" .. self.objectID .. " requested_original_captain=" .. point(captainAnchor))
    self:capture("normal-birth")
    if distance(actor.position,captainAnchor)>.75 then error("unsupported captain admission outside reported anchor region") end
    self:log("captain_admitted_xy_near_report=true; raw native full-handle association/root independently decide actual birth")
    -- The original capture's long pursuit followed an earlier Puller cast.
    -- Observe the opening transfer instead of submitting input it cancels.
    local openingDeadline=scenario.Time()+8000
    local isOpeningSettled=false
    repeat
        world,native,actor=self:read()
        if inputReady(native) and world.hero.is_movement_available and world.hero.movement_position
            and distance(native.position,actor.position)<1
            and distance(native.position,world.hero.movement_position)<.75 then
            isOpeningSettled=true
            break
        end
        check(scenario.Sleep(150))
    until scenario.Time()>=openingDeadline
    if not isOpeningSettled then error("opening transfer did not settle; no movement submitted") end
    self:log("opening_transfer_settled=true; actual native Puller receipt and timing require raw evidence")
    local origin=scenario.Time()
    check(scenario.Parallel({
        movement=function()
            self:walk(southeast,"southeast")
            self:walk(west,"west-turn")
            repeat self:read();check(scenario.Sleep(150)) until scenario.Time()>=origin+30000
        end,
        captures=function()
            for _,offset in ipairs({3000,10000,20000,28000}) do
                local remaining=origin+offset-scenario.Time()
                if remaining>0 then check(scenario.Sleep(math.ceil(remaining))) end
                self:capture("turn-" .. offset)
            end
        end,
    }))
    self:log("COLLECTION_COMPLETE; inspect full352/partial340/stops, both native actors, facing/velocity,0x91/0x92/0x90/hits; no original-layout or drift pass")
end

return function()
    check(scenario.RequireAPI(1))
    local server=must(scenario.StartServer({}))
    local profile=must(server:CreateProfile({name="pulsar-turn",hero_nouns={1667741389,3618328019,749013658},chain_progression=21}))
    local client=must(profile:Launch({client_id="pulsar-turn",launch_mode="normal",timeout_ms=90000}))
    must(client:Login());must(client.Scene:Wait(scene.Arsenal))
    must(client.World:Configure({run_seed=104729,is_ambient_population_suppressed=true}))
    must(client.Scene:Set(scene.Navigation));must(client.Mission:Enter(22))
    local world=must(client.World:Ready())
    local native=must(client.World:SnapshotNative()).gameplay_state
    if not native or not native.is_available or not native.position or not native.controlled_handle then error("initial native hero unavailable") end
    must(client.World:RestoreHero({maximum_hit_point=1000000,hit_point=1000000}))
    local trial=setmetatable({client=client,pin={pid=client.PID,instance=client.InstanceID,user=world.user_id,
        game=world.game_id,peer=world.peer_generation,transport=world.transport_generation,zone=world.zone_generation,
        hero=world.hero.object_id,noun=world.hero.noun,handle=native.controlled_handle}},Trial)
    local completed,failure=pcall(Trial.collect,trial)
    if not completed then
        local report,captureError=client.Diagnostics:Capture("pulsar-turn-failure")
        error(tostring(failure) .. "; evidence=" .. tostring(report and report.manifest_path or captureError))
    end
end

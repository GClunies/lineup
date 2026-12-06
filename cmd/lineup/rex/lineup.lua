-- lineup writes this file each time it opens the Hub, so an edit here is lost.
-- To load it, add require("lineup") to init.lua.

-- A server older than API revision 17 can't ask, so it gets no actions.
if rex.ui == nil then
  return
end

-- rex.exec runs a command with the Rex server's PATH.
local LINEUP = "{{lineup}}"

local function lineup(args, env)
  local argv = { LINEUP }
  for _, a in ipairs(args) do
    argv[#argv + 1] = a
  end
  local r, err = rex.exec(argv, { timeout = 25, env = env })
  if r == nil then
    error(err, 0)
  end
  if not r.ok then
    error(r.stderr ~= "" and r.stderr or ("lineup exited with " .. r.code), 0)
  end
  return r.stdout
end

local ICON = { build = "branch", review = "person" }

local function why(t)
  return t.note or t.stage
end

local function find(list, id)
  for _, x in ipairs(list) do
    if x.id == id then
      return x
    end
  end
end

local function taskItem(t)
  return { id = t.id, title = t.id .. "  " .. t.title, subtitle = why(t), icon = ICON[t.kind] }
end

local function pick(title, tasks)
  local items = {}
  for _, t in ipairs(tasks) do
    items[#items + 1] = taskItem(t)
  end
  local id, reason = rex.ui.pick{ title = title, placeholder = "Filter Tasks", items = items }
  return find(tasks, id), reason
end

local function board()
  return rex.json.decode(lineup({ "ls", "--json" }))
end

local function tasksWhere(v, keep)
  local out = {}
  for _, t in ipairs(v.tasks) do
    if keep(t) then
      out[#out + 1] = t
    end
  end
  return out
end

-- pickTask asks for one Task of the Board that keep accepts. With none, it
-- says so in an empty list.
local function pickTask(title, none, keep)
  local tasks = tasksWhere(board(), keep)
  if #tasks == 0 then
    rex.ui.pick{ title = none, items = {} }
    return nil, "none"
  end
  return pick(title, tasks)
end

local function onBoard(t)
  return t.stage_key ~= "done" or t.tab
end

-- openable reports whether lineup open focuses or restores a Worker for the
-- Task, as the Board's enter does. A Done build Task with no tab resumes its
-- Worker in the kept worktree, or read-only after lineup removed it.
local function openable(t)
  return onBoard(t) or t.kind == "build"
end

local function notDone(t)
  return t.stage_key ~= "done"
end

-- NOUNS name the work of each threshold kind, many of it.
local NOUNS = { projects = "Projects", build = "build Tasks", review = "review Tasks", qa = "QA Tasks" }

-- start runs the lineup command cmd, for example { "add", "ENG-9" }, which
-- starts a Task. Past a threshold, cmd fails with "over threshold: build 5/5",
-- and start asks once whether to start the Task anyway (PROD-PALETTE-005).
-- leave is the choice that starts nothing.
local function start(cmd, leave)
  local ok, out = pcall(lineup, cmd)
  if ok then
    return out
  end
  local kind, count, threshold = tostring(out):match("over threshold: (%a+) (%d+)/(%d+)")
  if kind == nil then
    error(out, 0)
  end
  local yes, reason = rex.ui.pick{
    title = (tonumber(count) + 1) .. " " .. (NOUNS[kind] or kind) .. ", threshold " .. threshold .. ". Start anyway?",
    items = {
      { id = "yes", title = "Start anyway" },
      { id = "leave", title = leave },
    },
  }
  if yes ~= "yes" then
    return nil, reason or "not started"
  end
  table.insert(cmd, 2, "--over-threshold")
  return lineup(cmd)
end

-- The agent Stages of each Kind, the ones that Run a Stage Again can run.
-- rexactions_test.go checks this table against the lifecycle package.
local AGENT_STAGES = {
  build = {
    { id = "working", title = "Working" },
    { id = "ci_debug", title = "CI debug" },
    { id = "responding", title = "Responding" },
  },
  review = {
    { id = "reviewing", title = "Reviewing" },
  },
  qa = {
    { id = "verifying", title = "Verifying" },
  },
  lead = {
    { id = "shaping", title = "Shaping" },
  },
}

local MODELS = { "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-1" }

-- needsMe lists the Tasks of lineup decide, then runs the choice that the
-- user picks for one of them (PROD-PALETTE-003).
local function needsMe()
  local tasks = rex.json.decode(lineup({ "decide", "--json" })).tasks
  if #tasks == 0 then
    rex.ui.pick{ title = "No Task needs you", items = {} }
    return { needs_you = 0 }
  end
  local title = #tasks == 1 and "1 Task needs you" or (#tasks .. " Tasks need you")
  local task, reason = pick(title, tasks)
  if task == nil then
    return { answered = false, reason = reason }
  end
  local choice = task.choices[1]
  if #task.choices > 1 or choice.id ~= "open" then
    local items = {}
    for _, c in ipairs(task.choices) do
      items[#items + 1] = { id = c.id, title = c.title }
    end
    local id
    id, reason = rex.ui.pick{ title = task.id .. ": " .. why(task), items = items }
    choice = find(task.choices, id)
    if choice == nil then
      return { task = task.id, answered = false, reason = reason }
    end
  end
  local argv = { "decide", task.id, choice.id }
  if choice.takes_text then
    local text
    text, reason = rex.ui.input{ title = task.id .. ": " .. why(task), placeholder = "Your words for the Worker", confirm = "Send to " .. task.id }
    if text == nil then
      return { task = task.id, choice = choice.id, answered = false, reason = reason }
    end
    argv[#argv + 1] = text
  end
  return { task = task.id, choice = choice.id, out = lineup(argv) }
end

rex.action{
  name = "lineup_next",
  title = "What Needs Me…",
  description = "Pick a lineup Task that needs you, then what to do about it.",
  category = "Lineup",
  keywords = "lineup needs you inbox decide",
  run = function(ctx, args)
    return needsMe()
  end,
}

-- tell asks for the user's words and types them into the Task's Worker.
local function tell(task)
  local text, reason = rex.ui.input{ title = "Tell " .. task.id, placeholder = "Your words for the Worker", confirm = "Send to " .. task.id }
  if text == nil then
    return { task = task.id, answered = false, reason = reason }
  end
  return { task = task.id, out = lineup({ "steer", task.id, text }) }
end

rex.action{
  name = "lineup_steer",
  title = "Tell a Worker…",
  description = "Type your words into a lineup Worker.",
  category = "Lineup",
  keywords = "lineup steer worker say",
  run = function(ctx, args)
    local task, reason = pickTask("Tell which Worker?", "No Worker runs", function(t) return t.live end)
    if task == nil then
      return { answered = false, reason = reason }
    end
    return tell(task)
  end,
}

rex.action{
  name = "lineup_goto",
  title = "Go to a Task…",
  description = "Focus a lineup Task's tab, or restore its Worker.",
  category = "Lineup",
  keywords = "lineup open focus jump switch tab",
  run = function(ctx, args)
    local task, reason = pickTask("Go to which Task?", "No Task is on the Board", openable)
    if task == nil then
      return { answered = false, reason = reason }
    end
    return { task = task.id, out = lineup({ "open", task.id }) }
  end,
}

rex.action{
  name = "lineup_start",
  title = "Start a Task…",
  description = "Start a lineup Task for an Issue.",
  category = "Lineup",
  keywords = "lineup start issue begin add",
  run = function(ctx, args)
    local issue, reason = rex.ui.input{ title = "Start which Issue?", placeholder = "ENG-614, owner/repo#12, LOCAL-7, or HOD-3", confirm = "Start the Task" }
    if issue == nil then
      return { answered = false, reason = reason }
    end
    issue = issue:match("^%s*(.-)%s*$")
    local out
    out, reason = start({ "add", issue }, "Do not start " .. issue)
    return { task = issue, started = out ~= nil, out = out, reason = reason }
  end,
}

rex.action{
  name = "lineup_adhoc",
  title = "Start an Ad Hoc Task…",
  description = "Give a Worker a job in a Repo, with no Issue.",
  category = "Lineup",
  keywords = "lineup ad hoc adhoc new task worker job",
  run = function(ctx, args)
    local repos, seen = {}, {}
    for _, t in ipairs(board().tasks) do
      if t.kind == "build" and t.repo ~= "" and not seen[t.repo] then
        seen[t.repo] = true
        repos[#repos + 1] = { id = t.repo, icon = "folder" }
      end
    end
    local repo, reason = rex.ui.pick{
      title = "In which Repo?",
      placeholder = "Filter Repos, or type a Repo name or path",
      items = repos,
      allow_other = true,
    }
    if repo == nil then
      return { answered = false, reason = reason }
    end
    if type(repo) == "table" then
      repo = repo.text
    end
    local text
    text, reason = rex.ui.input{ title = "What must the Worker do in " .. repo .. "?", placeholder = "The job, in your words", confirm = "Start the Task" }
    if text == nil then
      return { repo = repo, answered = false, reason = reason }
    end
    local out
    out, reason = start({ "add", "--repo", repo, text }, "Do not start it")
    return { task = out and out:match("^(%S+)"), started = out ~= nil, out = out, reason = reason }
  end,
}

rex.action{
  name = "lineup_review",
  title = "Review a PR…",
  description = "Start a lineup review of someone else's PR.",
  category = "Lineup",
  keywords = "lineup review pr pull request",
  run = function(ctx, args)
    local url, reason = rex.ui.input{ title = "Review which PR?", placeholder = "https://github.com/owner/repo/pull/12", confirm = "Start the review" }
    if url == nil then
      return { answered = false, reason = reason }
    end
    local out
    out, reason = start({ "review", url }, "Do not start the review")
    return { pr = url, started = out ~= nil, out = out, reason = reason }
  end,
}

-- closeTask asks again, then closes the Task.
local function closeTask(task)
  local yes, reason = rex.ui.pick{
    title = "Close " .. task.id .. "?",
    items = {
      { id = "close", title = "Close " .. task.id, subtitle = "End the Task, and close its tab and worktree" },
      { id = "keep", title = "Keep " .. task.id },
    },
  }
  if yes ~= "close" then
    return { task = task.id, closed = false, reason = reason or "kept" }
  end
  return { task = task.id, closed = true, out = lineup({ "close", task.id }) }
end

rex.action{
  name = "lineup_close",
  title = "Close a Task…",
  description = "End a lineup Task, and close its tab and worktree.",
  category = "Lineup",
  keywords = "lineup close end stop cancel task",
  run = function(ctx, args)
    local task, reason = pickTask("Close which Task?", "No Task is open", onBoard)
    if task == nil then
      return { answered = false, reason = reason }
    end
    return closeTask(task)
  end,
}

rex.action{
  name = "lineup_close_here",
  title = "Close This Task",
  description = "End the lineup Task of this tab, and close its tab and worktree.",
  category = "Lineup",
  keywords = "lineup close end stop cancel this task tab",
  run = function(ctx, args)
    if ctx.block_id == nil then
      error("open the palette in a Task's tab", 0)
    end
    local yes, reason = rex.ui.pick{
      title = "Close the Task of this tab?",
      items = {
        { id = "close", title = "Close the Task", subtitle = "End the Task, and close its tab and worktree" },
        { id = "keep", title = "Keep the Task" },
      },
    }
    if yes ~= "close" then
      return { closed = false, reason = reason or "kept" }
    end
    return { closed = true, out = lineup({ "close" }, { REX_BLOCK = ctx.block_id }) }
  end,
}

rex.action{
  name = "lineup_archive",
  title = "Archive Done Tasks…",
  description = "Close the tabs and worktrees of Done lineup Tasks, and hide them from the Board.",
  category = "Lineup",
  keywords = "lineup archive done clean hide",
  run = function(ctx, args)
    local items = {}
    for _, t in ipairs(tasksWhere(board(), function(t) return t.stage_key == "done" end)) do
      items[#items + 1] = taskItem(t)
    end
    if #items == 0 then
      rex.ui.pick{ title = "No Task is Done", items = {} }
      return { archived = 0 }
    end
    local ids, reason = rex.ui.pick{ title = "Archive which Tasks?", placeholder = "Filter Done Tasks", items = items, multiple = true, confirm = "Archive" }
    if ids == nil then
      return { answered = false, reason = reason }
    end
    for _, id in ipairs(ids) do
      lineup({ "archive", id })
    end
    return { archived = #ids, tasks = ids }
  end,
}

-- rerunStage asks for an agent Stage of the Task, its own Stage first, and
-- types that Stage's prompt into its Worker again.
local function rerunStage(task)
  local items = {}
  for _, st in ipairs(AGENT_STAGES[task.kind] or {}) do
    local item = { id = st.id, title = st.title }
    if st.id == task.stage_key then
      item.detail = "now"
      table.insert(items, 1, item)
    else
      items[#items + 1] = item
    end
  end
  local stage, reason = rex.ui.pick{ title = "Run which Stage of " .. task.id .. "?", items = items }
  if stage == nil then
    return { task = task.id, answered = false, reason = reason }
  end
  return { task = task.id, stage = stage, out = lineup({ "rerun", task.id, stage }) }
end

rex.action{
  name = "lineup_rerun",
  title = "Run a Stage Again…",
  description = "Type a Stage's prompt into a lineup Worker again.",
  category = "Lineup",
  keywords = "lineup rerun retry again stage prompt",
  run = function(ctx, args)
    local task, reason = pickTask("Run a Stage of which Task?", "No Task has started", notDone)
    if task == nil then
      return { answered = false, reason = reason }
    end
    return rerunStage(task)
  end,
}

-- TASK_ACTIONS runs each action that lineup here lists, by its ID.
-- rexactions_test.go checks that it runs each one.
local TASK_ACTIONS = {
  merge = function(task)
    return { task = task.id, out = lineup({ "merge", task.id }) }
  end,
  steer = tell,
  rerun = rerunStage,
  open = function(task, a)
    rex.client.queue("client.url.open", { url = a.url })
    return { task = task.id, url = a.url }
  end,
  close = closeTask,
  archive = function(task)
    return { task = task.id, out = lineup({ "archive", task.id }) }
  end,
}

rex.action{
  name = "lineup_here",
  title = "Lineup Here…",
  description = "Act on the lineup Task of this tab, or see what needs you.",
  category = "Lineup",
  keywords = "lineup here this tab task actions chord merge steer rerun open close",
  run = function(ctx, args)
    local env = ctx.block_id and { REX_BLOCK = ctx.block_id } or nil
    local here = rex.json.decode(lineup({ "here", "--json" }, env))
    local task = here.task
    if task == nil then
      return needsMe()
    end
    local items = {}
    for _, a in ipairs(here.actions) do
      items[#items + 1] = { id = a.id, title = a.title, detail = a.key }
    end
    local id, reason = rex.ui.pick{ title = task.id .. "  " .. task.title, items = items }
    local a = find(here.actions, id)
    if a == nil then
      return { task = task.id, answered = false, reason = reason }
    end
    local result = TASK_ACTIONS[a.id](task, a)
    result.action = a.id
    return result
  end,
}

-- countText is a threshold count as lineup threshold prints it, for example
-- build 4/5, or qa 0, no threshold.
local function countText(t)
  if t.threshold == 0 then
    return t.kind .. " " .. t.count .. ", no threshold"
  end
  return t.kind .. " " .. t.count .. "/" .. t.threshold
end

rex.action{
  name = "lineup_threshold",
  title = "Set a Threshold…",
  description = "Set how much lineup work of one kind you hold at once.",
  category = "Lineup",
  keywords = "lineup threshold limit concurrency build review qa projects",
  run = function(ctx, args)
    local v = board()
    local items = {}
    for _, t in ipairs(v.thresholds or {}) do
      items[#items + 1] = { id = t.kind, title = countText(t) }
    end
    local kind, reason = rex.ui.pick{ title = "Set which threshold?", items = items }
    if kind == nil then
      return { answered = false, reason = reason }
    end
    local current = {}
    for _, t in ipairs(v.thresholds) do
      if t.kind == kind then
        current = t
      end
    end
    local text
    text, reason = rex.ui.input{
      title = "The " .. kind .. " threshold: " .. countText(current),
      placeholder = "A number of 1 or more, or off",
      value = (current.threshold or 0) > 0 and tostring(current.threshold) or "",
      confirm = "Set the threshold",
    }
    if text == nil then
      return { kind = kind, answered = false, reason = reason }
    end
    local value = text:match("^%s*(.-)%s*$")
    local n = tonumber(value)
    if value ~= "off" and (n == nil or n < 1 or n ~= math.floor(n)) then
      error("the threshold must be a whole number of 1 or more, or off, not " .. text, 0)
    end
    if value ~= "off" then
      value = tostring(n)
    end
    return { kind = kind, threshold = value, out = lineup({ "threshold", kind, value }) }
  end,
}

rex.action{
  name = "lineup_reviews_pause",
  title = "Pause Reviews",
  description = "Stop every lineup review queue from starting reviews.",
  category = "Lineup",
  keywords = "lineup reviews pause stop hold queue",
  run = function(ctx, args)
    return { out = lineup({ "reviews", "pause" }) }
  end,
}

rex.action{
  name = "lineup_reviews_resume",
  title = "Resume Reviews",
  description = "Let the lineup review queues start reviews again.",
  category = "Lineup",
  keywords = "lineup reviews resume start unpause queue",
  run = function(ctx, args)
    return { out = lineup({ "reviews", "resume" }) }
  end,
}

rex.action{
  name = "lineup_reviews_start",
  title = "Start Waiting Reviews…",
  description = "Start the lineup reviews that wait at the review threshold.",
  category = "Lineup",
  keywords = "lineup reviews start waiting wait threshold queue",
  run = function(ctx, args)
    local wait = board().reviews_wait or {}
    if #wait == 0 then
      rex.ui.pick{ title = "No review waits", items = {} }
      return { waiting = 0 }
    end
    -- The question names each PR, and a yes starts exactly those (PROD-REVIEW-020).
    local names, cmd = {}, { "reviews", "start", "--over-threshold" }
    for _, w in ipairs(wait) do
      names[#names + 1] = w.repo:match("[^/]+$") .. "#" .. w.number .. " " .. w.title
      cmd[#cmd + 1] = w.url
    end
    local one = #wait == 1
    local yes, reason = rex.ui.pick{
      title = "Start " .. (one and "1 waiting review" or (#wait .. " waiting reviews")) .. " past the review threshold?",
      items = {
        { id = "yes", title = one and "Start it" or "Start them", subtitle = table.concat(names, " · ") },
        { id = "leave", title = one and "Leave it waiting" or "Leave them waiting" },
      },
    }
    if yes ~= "yes" then
      return { started = false, reason = reason or "left waiting" }
    end
    return { started = true, out = lineup(cmd) }
  end,
}

rex.action{
  name = "lineup_model",
  title = "Set a Task's Model…",
  description = "Pick the model of a lineup Task's next Worker.",
  category = "Lineup",
  keywords = "lineup model claude opus sonnet haiku set",
  run = function(ctx, args)
    local task, reason = pickTask("Set the model of which Task?", "No Task is open", notDone)
    if task == nil then
      return { answered = false, reason = reason }
    end
    local model
    model, reason = rex.ui.pick{
      title = "Model for " .. task.id .. "'s next Worker",
      placeholder = "Filter models, or type a model ID",
      items = MODELS,
      allow_other = true,
    }
    if model == nil then
      return { task = task.id, answered = false, reason = reason }
    end
    if type(model) == "table" then
      model = model.text
    end
    return { task = task.id, model = model, out = lineup({ "set", task.id, "model=" .. model }) }
  end,
}

rex.action{
  name = "lineup_config",
  title = "Configure lineup…",
  description = "Open the lineup config panel in a new tab.",
  category = "Lineup",
  keywords = "lineup config configure settings preferences",
  run = function(ctx, args)
    if ctx.session_id == nil then
      error("open the palette in a Rex session to open the panel", 0)
    end
    local r, err = rex.call("session.new_window", {
      session_id = ctx.session_id,
      window_label = "lineup config",
      layout = {
        block = {
          flavor = "com.superlogical.terminal.shell",
          label = "CONFIG",
          options = { command = { LINEUP, "config" } },
        },
      },
    })
    if r == nil then
      error(err, 0)
    end
    return { window = r.window_id }
  end,
}

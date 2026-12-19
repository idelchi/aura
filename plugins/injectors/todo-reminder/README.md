# todo-reminder

In auto mode, remind the model to review unfinished todos every `interval` iterations (default 20). Set `interval` to
zero to disable reminders. The default `role: assistant` is a self-reminder. Set `role: user` for models that treat a
trailing assistant message as a completed reply.

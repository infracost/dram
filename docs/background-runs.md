# Background runs and budget

## Background runs

`setup` turns on a background run unless you switch it off there, and starts
the first run at once. `dram schedule on` also turns it on, but starts a run at
once only on macOS.

The background run calls `dram run --scheduled` every `schedule.every` (6
hours by default). It runs under your own user through launchd, systemd or
Task Scheduler. Each run reads new history, reviews what fits the budget,
saves a report and exits.

```sh
dram schedule      # is it on, and when it last ran
dram schedule off  # stop background runs
```

`schedule off` removes the scheduled job and keeps your settings and reports.

## Budget

Reviews and recommendation refreshes cost money on your agent accounts. So
every run, background or not, shares one budget: `budget.usd_30d`. The default
is $100 over a rolling 30 days, priced at API rates. On a subscription plan,
the budget measures how much of the plan the runs use, not a bill.

When the budget is used up, runs reuse earlier reviews until older ones age
out.

Prices come from cost.dev. Dram fetches them at most once a day and keeps
them in the state directory. A run fetches them, and so does the plugin's
spend read (`dram stats`). Until one of them has reached cost.dev once,
nothing is priced and no new reviews run.

```sh
dram config set budget.usd_30d 200  # raise the budget
```

## Paced recommendation refreshes

The recommendation refresh that a run starts is paced: over any 7 days, it
may spend 7 days' share of the budget ($23.33 at the default). If that share
cannot cover every session, the refresh reads a sample, newest sessions
first.

`dram recommendations refresh` is not paced. `--estimate` shows what a paced
refresh would read and spend, without a call to a model. See
[recommendations.md](recommendations.md).

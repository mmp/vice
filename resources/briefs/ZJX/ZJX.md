::: if tcp:66,tcp:65,tcp:47,tcp:48,tcp:50,tcp:49
::: if KFAY
# ZJX East Area

All six East Area sectors are consolidated on 66 Aiken by default. When more controllers join, 65 stays with 66, 48 goes with 47, and 49 goes with 50.

Facility info sourced from the Virtual Jacksonville ARTCC (vZJX En Route SOP v1.4, effective 01/22/2026).

| Sector | Name | Altitudes | Freq |
|---|---|---|---|
| 65 | Ridgeway | UH FL350+ (over Aiken) | 134.975 |
| 48 | Georgetown | UH FL350+ (over Summer) | 133.625 |
| 49 | Moultrie | UH FL350+ (over Alma) | 133.300 |
| 66 | Aiken | HI FL240-FL340 | 127.875 |
| 47 | Summer | HI FL240-FL340 | 124.075 |
| 50 | Alma | HI FL240-FL340 | 135.975 |

## Running this scenario
This file works through thousands of predefined routes which contain AI specific actions along them. Instead of working a single sector all by yourself, you work it with 20+ AI controllers around you so you don't feel alone. Please note the following while running the scenario:
1. This file is not perfect. Aircraft routing can be messed up. If you see a handoff/pointout you dont like, don't take it.
2. All AI controller pointouts are assumed to be accepted. There is no functionality to reject it.
3. If you vector someone off course, vector them towards their route and tell them to proceed on course. Do not clear them direct. They will proceed back to their route without doing any weird turns, so long as you turn them towards their route.
4. Avoid giving shortcuts to aircraft. That will ruin the Ai automation.
5. If this briefing does not make sense, read the actual SOP/LOAs on the vZJX website: https://zjxartcc.org
6. Aircraft may not spawn instantly when you first load in. If you want to rush things, you can fast forward. Please note: if you do not take the handoff, the AI automation actions will still take affect.
7. Act promptly while controlling. The AI will literally do it for you if you do not take the handoff. For each sector you have around a ~1-2 minute buffer to accept it before the AI does something on their own.
8. Reference to point 1: Departure aircraft routes are completely hidden. It only shows the SID out of that airport. This is a vice limitation; it does not mean that they are messed up. They will still fly all the way to their destination: thus point 3 and 4.
9. These ZJX files are developed solely for historical traffic. Overflights are not counted.
10. The AI controllers only know when to climb/descend/handoff/pointout. They do not separate aircraft. You are prone to getting stacks / conflicts handed to you.
11. Automated Information Transfer (AIT) procedures are NOT simulated in vice. The AI controllers will hand the aircraft to you, which you shall handoff to the next sector and switch the comms promptly.
12. Descend via may not work with some arrival aircraft. In that case, use a crossing restriction.
13. Best practices: Handoff ASAP, pointout when necessary, use the ERAM predicted track lines, and read the procedures!!!!!!!!!!!!!!!!!!!!!!!!!!!!

## Ultra-high sectors and neighbors

```videomap Ultra-high sectors FL350 and above
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N035.42.00.000,W084.17.60.000 N029.41.60.000,W077.24.00.000

polygon: N032.51.25.834,W081.51.10.850 N032.53.24.396,W081.50.36.730 N033.53.45.366,W081.50.21.844 N034.11.41.255,W081.38.53.372 N034.17.36.996,W081.34.28.013 N034.25.33.611,W081.14.24.486 N034.42.11.002,W080.34.41.002 N034.48.53.287,W080.15.45.172 N034.51.03.758,W080.08.26.855 N034.51.40.381,W079.54.33.678 N034.43.22.875,W079.43.30.183 N032.47.17.181,W080.51.34.869 N032.24.04.234,W081.23.38.720 N032.23.04.567,W081.24.34.502 N032.40.57.967,W081.54.01.988
polygon: N034.43.22.422,W079.43.30.444 N034.26.10.428,W079.19.35.810 N034.27.48.575,W078.46.22.123 N033.58.07.425,W078.06.55.929 N033.50.15.349,W078.08.25.728 N033.50.15.349,W078.23.18.449 N032.30.58.514,W079.08.26.304 N031.59.56.404,W079.17.44.246 N032.23.39.116,W080.13.31.861 N032.46.58.096,W080.51.46.061
polygon: N031.54.28.938,W082.44.16.963 N032.09.26.852,W082.20.07.260 N032.33.45.000,W081.56.00.002 N032.40.50.776,W081.53.50.147 N032.23.04.567,W081.24.34.502 N032.01.40.483,W081.30.01.840 N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.32.931,W083.06.46.716
polygon: N031.40.31.054,W084.09.20.412 N031.40.52.524,W084.06.26.345 N031.40.52.525,W083.06.55.539 N030.56.13.575,W082.46.50.384 N030.27.26.461,W083.02.12.847 N030.24.26.856,W083.09.24.331 N030.17.52.530,W084.18.00.000 N031.39.26.967,W084.18.00.000
polygon: N030.22.02.847,W083.34.56.614 N030.24.11.251,W083.12.51.423 N029.42.00.000,W082.57.16.899 N029.42.00.000,W084.18.00.000 N030.17.52.530,W084.18.00.000
polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.42.00.000,W081.54.00.887 N029.42.00.000,W082.56.01.300 N030.24.11.946,W083.12.51.700
polygon: N030.27.48.891,W081.57.03.563 N030.49.09.239,W081.33.29.857 N030.33.41.402,W081.20.06.605 N030.34.56.035,W080.57.57.398 N030.34.42.240,W079.41.28.851 N029.49.36.107,W079.53.36.842 N029.48.34.432,W079.54.33.128 N029.48.17.643,W079.54.19.803 N029.42.00.000,W079.56.01.515 N029.42.00.000,W081.54.00.393 N030.11.53.470,W082.03.02.283
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N032.01.40.483,W081.30.01.840 N032.23.04.567,W081.24.34.502 N032.24.04.234,W081.23.38.720 N032.47.03.116,W080.51.54.295 N032.23.39.116,W080.13.31.861 N031.59.56.404,W079.17.44.246 N030.34.42.289,W079.41.46.519 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.543,W081.33.30.111
polygon: N030.34.41.788,W079.41.28.964 N030.34.58.862,W079.41.41.837 N031.59.56.402,W079.17.44.247 N032.30.58.505,W079.08.26.307 N033.50.15.342,W078.23.18.453 N033.50.15.392,W078.08.25.855 N033.58.07.416,W078.06.55.931 N033.25.48.393,W077.24.00.000 N030.01.08.587,W077.24.00.000 N030.12.00.986,W079.17.11.948 N029.49.36.099,W079.53.36.844
polygon: N035.23.00.006,W079.48.15.008 N035.06.30.002,W080.00.00.000 N034.51.20.002,W080.08.50.006 N034.42.11.002,W080.34.41.002 N034.17.36.996,W081.34.28.013 N033.59.07.004,W081.48.15.995 N033.53.20.000,W081.50.59.993 N033.47.52.994,W082.26.26.012 N034.32.49.999,W082.59.23.003 N035.04.59.995,W082.05.59.993 N035.14.00.002,W082.03.00.011 N035.21.30.002,W082.04.14.992 N035.35.10.007,W081.33.15.008 N035.40.29.996,W081.18.40.000 N035.42.00.000,W081.17.04.182 N035.42.00.000,W079.46.38.512
polygon: N033.53.20.000,W081.50.59.993 N032.53.29.998,W081.50.37.007 N032.33.45.000,W081.56.00.002 N032.26.00.002,W082.03.59.998 N032.17.30.005,W082.11.59.989 N032.10.00.005,W082.20.00.010 N031.54.50.000,W082.44.30.008 N032.44.00.002,W083.33.40.000 N033.07.44.998,W083.53.40.009 N034.04.35.000,W083.45.14.998 N034.32.49.999,W082.59.23.003 N033.47.52.994,W082.26.26.012
polygon: N031.54.50.000,W082.44.30.008 N031.40.59.995,W083.06.45.011 N031.40.59.995,W084.05.59.993 N031.39.28.567,W084.18.00.000 N034.02.35.791,W084.18.00.000 N034.04.35.000,W083.45.14.998 N033.07.44.998,W083.53.40.009 N032.44.00.002,W083.33.40.000
polygon: N035.39.28.242,W077.37.43.010 N034.29.54.712,W078.43.05.207 N034.24.06.282,W078.41.29.998 N034.26.39.995,W078.45.00.000 N034.25.29.996,W079.20.00.010 N034.50.59.993,W079.54.59.990 N034.51.20.002,W080.08.50.006 N035.06.30.002,W080.00.00.000 N035.23.00.006,W079.48.15.008 N035.42.00.000,W079.46.38.512 N035.42.00.000,W077.36.49.590
polygon: N035.42.00.000,W077.36.49.590 N035.42.00.000,W077.24.00.000 N033.26.16.409,W077.24.00.000 N033.50.30.001,W077.55.58.764 N033.50.31.006,W078.09.39.024 N033.59.53.952,W078.22.39.468 N034.09.30.424,W078.21.33.394 N034.24.06.282,W078.41.29.998 N034.29.54.712,W078.43.05.207 N035.39.28.242,W077.37.43.010
polygon: N030.04.12.198,W077.56.11.659 N030.01.05.457,W077.24.00.000 N029.42.00.000,W077.24.00.000 N029.42.00.000,W077.57.20.115
polygon: N030.08.31.517,W078.40.54.091 N030.04.12.198,W077.56.11.659 N029.42.00.000,W077.57.20.115 N029.42.00.000,W078.45.24.395
polygon: N029.49.23.794,W079.53.56.147 N030.11.59.811,W079.17.02.926 N030.08.31.517,W078.40.54.091 N029.42.00.000,W078.45.24.395 N029.42.00.000,W079.55.56.511
point: N033.38.27.006,W081.06.25.843
label: 65 Ridgeway FL350+
label: 134.975
point: N033.15.30.001,W079.39.25.170
label: 48 Georgetown FL350+
label: 133.625
point: N031.28.34.498,W082.18.11.205
label: 49 Moultrie FL350+
label: 133.300
point: N031.12.00.000,W083.36.00.000
label: ZJX 32 Ozark FL370-UNL
label: 120.325
point: N030.00.16.183,W083.41.15.053
label: ZJX 85 Micanopy FL350+
label: 128.625
point: N030.12.00.000,W082.48.00.000
label: ZJX 87 Lawtey FL350+
label: 132.825
point: N030.17.38.738,W080.53.21.376
label: ZJX 76 Keystone FL350+
label: 135.450
point: N031.36.00.000,W080.36.00.000
label: ZJX 67 Hunter FL350+
label: 132.425
point: N033.06.00.000,W078.12.00.000
label: ZJX 51 Knemo FL370+
label: 120.125
point: N035.24.00.000,W080.54.00.000
label: ZTL 28 High Rock FL350+
label: 125.025
point: N033.24.00.000,W082.42.00.000
label: ZTL 23 Clark Hill FL350+
label: 124.325
point: N032.18.00.000,W083.36.00.000
label: ZTL 27 Hampton FL350+
label: 125.825
point: N035.10.42.464,W079.01.23.785
label: ZDC 36 Raleigh FL240+
label: 118.925
point: N035.01.21.031,W077.47.25.827
label: ZDC 09 Dixon SFC-UNL
label: 118.825
point: N029.51.52.603,W077.40.24.547
label: ZMA 19 Nucar SFC-UNL
label: 123.675
point: N029.53.26.970,W078.20.03.459
label: ZMA 18 Adoor SFC-UNL
label: 134.350
point: N029.55.38.951,W079.10.10.210
label: ZMA 17 Bgdog SFC-UNL
label: 128.650
```

## High sectors and neighbors

```videomap High sectors FL240-FL340
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N035.42.00.000,W084.17.60.000 N029.41.60.000,W077.24.00.000

polygon: N032.51.25.834,W081.51.10.850 N032.53.24.396,W081.50.36.730 N033.53.45.366,W081.50.21.844 N034.11.41.255,W081.38.53.372 N034.17.36.996,W081.34.28.013 N034.25.33.611,W081.14.24.486 N034.42.11.002,W080.34.41.002 N034.48.53.287,W080.15.45.172 N034.51.03.758,W080.08.26.855 N034.51.40.381,W079.54.33.678 N034.43.22.875,W079.43.30.183 N032.47.17.181,W080.51.34.869 N032.24.04.234,W081.23.38.720 N032.23.04.567,W081.24.34.502 N032.40.57.967,W081.54.01.988
polygon: N034.43.22.422,W079.43.30.444 N034.26.10.428,W079.19.35.810 N034.27.48.575,W078.46.22.123 N033.58.07.425,W078.06.55.929 N033.50.15.349,W078.08.25.728 N033.50.15.349,W078.23.18.449 N032.30.58.514,W079.08.26.304 N031.59.56.404,W079.17.44.246 N032.23.39.116,W080.13.31.861 N032.46.58.096,W080.51.46.061
polygon: N031.54.28.938,W082.44.16.963 N032.09.26.852,W082.20.07.260 N032.33.45.000,W081.56.00.002 N032.40.50.776,W081.53.50.147 N032.23.04.567,W081.24.34.502 N032.01.40.483,W081.30.01.840 N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.32.931,W083.06.46.716
polygon: N030.42.07.074,W083.49.34.630 N031.40.31.054,W084.09.20.412 N031.40.52.525,W084.06.26.334 N031.40.52.525,W083.06.55.530 N030.56.13.575,W082.46.50.384 N030.27.26.453,W083.02.12.851 N030.24.26.852,W083.09.24.340 N030.22.05.187,W083.34.32.464
polygon: N030.22.02.847,W083.34.56.614 N030.24.11.251,W083.12.51.423 N029.42.00.000,W082.57.16.899 N029.42.00.000,W084.18.00.000 N030.17.52.530,W084.18.00.000
polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.42.00.000,W081.54.00.887 N029.42.00.000,W082.56.01.300 N030.24.11.946,W083.12.51.700
polygon: N030.27.48.899,W081.57.03.560 N030.49.08.983,W081.33.30.139 N030.33.41.389,W081.20.06.709 N030.17.52.051,W081.19.36.937 N029.42.00.000,W081.17.23.867 N029.42.00.000,W081.54.00.887 N030.11.53.470,W082.03.02.283
polygon: N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.55.115,W080.58.13.774 N030.34.42.292,W079.41.47.427 N030.33.32.430,W079.41.47.622 N029.49.36.099,W079.53.36.844 N029.48.34.214,W079.54.33.678 N029.48.29.607,W079.54.16.571 N029.42.00.000,W079.56.01.507 N029.42.00.000,W081.17.23.867
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N032.01.40.483,W081.30.01.840 N032.23.04.567,W081.24.34.502 N032.24.04.234,W081.23.38.720 N032.47.03.116,W080.51.54.295 N032.23.39.116,W080.13.31.861 N031.59.56.404,W079.17.44.246 N030.34.42.289,W079.41.46.519 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.543,W081.33.30.111
polygon: N033.25.48.398,W077.24.00.000 N031.27.45.644,W077.24.00.000 N031.59.56.404,W079.17.44.246 N032.30.58.514,W079.08.26.304 N033.50.15.349,W078.23.18.449 N033.50.15.349,W078.08.25.728 N033.58.07.425,W078.06.55.929
polygon: N031.59.56.404,W079.17.44.246 N031.27.45.644,W077.24.00.000 N030.01.08.587,W077.24.00.000 N030.12.00.997,W079.17.12.001 N029.49.36.099,W079.53.36.844 N030.34.42.240,W079.41.28.842 N030.34.42.289,W079.41.46.519
polygon: N035.23.00.006,W079.48.15.008 N035.06.59.994,W079.59.38.990 N034.51.20.002,W080.08.50.006 N034.45.09.461,W080.28.17.112 N034.26.00.002,W081.14.30.008 N035.06.52.002,W081.11.46.997 N035.17.59.996,W081.18.50.000 N035.37.44.998,W081.26.10.000 N035.40.29.996,W081.18.40.000 N035.42.00.000,W081.17.04.182 N035.42.00.000,W079.46.38.512
polygon: N034.26.00.002,W081.14.30.008 N034.17.46.882,W081.34.59.405 N034.11.41.255,W081.38.53.372 N033.59.07.004,W081.48.15.995 N033.53.20.000,W081.50.59.993 N033.47.52.994,W082.26.26.012 N033.32.33.000,W083.50.01.000 N034.04.35.000,W083.45.14.998 N034.32.49.999,W082.59.23.003 N035.04.59.995,W082.05.59.993 N035.14.00.002,W082.03.00.011 N035.21.30.002,W082.04.14.992 N035.35.10.007,W081.33.15.008 N035.37.44.998,W081.26.10.000 N035.17.59.996,W081.18.50.000 N035.06.52.002,W081.11.46.997
polygon: N033.53.20.000,W081.50.59.993 N032.53.29.998,W081.50.37.007 N032.37.59.119,W081.54.50.737 N032.33.14.921,W081.56.31.051 N032.10.00.005,W082.20.00.010 N031.54.50.000,W082.44.30.008 N032.44.00.002,W083.33.40.000 N033.07.44.998,W083.53.40.009 N033.32.33.000,W083.50.01.000 N033.47.52.994,W082.26.26.012
polygon: N034.02.59.996,W084.11.29.998 N034.04.35.000,W083.45.14.998 N033.07.44.998,W083.53.40.009 N032.44.00.002,W083.33.40.000 N031.54.50.000,W082.44.30.008 N031.40.59.995,W083.06.45.011 N031.40.59.995,W084.05.59.993 N031.39.28.567,W084.18.00.000 N034.02.35.791,W084.18.00.000
polygon: N035.39.28.242,W077.37.43.010 N034.29.54.712,W078.43.05.207 N034.24.06.282,W078.41.29.998 N034.26.39.995,W078.45.00.000 N034.25.29.996,W079.20.00.010 N034.50.59.993,W079.54.59.990 N034.51.20.002,W080.08.50.006 N035.06.30.002,W080.00.00.000 N035.23.00.006,W079.48.15.008 N035.42.00.000,W079.46.38.512 N035.42.00.000,W077.36.49.590
polygon: N035.42.00.000,W077.36.49.590 N035.42.00.000,W077.24.00.000 N033.26.16.409,W077.24.00.000 N033.50.30.001,W077.55.58.764 N033.50.31.006,W078.09.39.024 N033.59.53.952,W078.22.39.468 N034.09.30.424,W078.21.33.394 N034.24.06.282,W078.41.29.998 N034.29.54.712,W078.43.05.207 N035.39.28.242,W077.37.43.010
polygon: N030.04.12.198,W077.56.11.659 N030.01.05.457,W077.24.00.000 N029.42.00.000,W077.24.00.000 N029.42.00.000,W077.57.20.115
polygon: N030.08.31.517,W078.40.54.091 N030.04.12.198,W077.56.11.659 N029.42.00.000,W077.57.20.115 N029.42.00.000,W078.45.24.395
polygon: N029.49.23.794,W079.53.56.147 N030.11.59.811,W079.17.02.926 N030.08.31.517,W078.40.54.091 N029.42.00.000,W078.45.24.395 N029.42.00.000,W079.55.56.511
point: N033.38.27.006,W081.06.25.843
label: 66 Aiken FL240-FL340
label: 127.875
point: N033.15.30.001,W079.39.25.170
label: 47 Summer FL240-FL340
label: 124.075
point: N031.28.34.498,W082.18.11.205
label: 50 Alma FL240-FL340
label: 135.975
point: N031.12.00.000,W083.36.00.000
label: ZJX 33 Geneva FL240-FL360
label: 125.050
point: N030.00.16.183,W083.41.15.053
label: ZJX 17 Perry FL240-FL340
label: 135.625
point: N030.12.00.000,W082.48.00.000
label: ZJX 78 Lake City FL240-FL340
label: 133.875
point: N030.14.31.907,W081.40.29.369
label: ZJX 75 Green Cove FL240-FL340
label: 127.475
point: N030.05.40.070,W080.34.11.864
label: ZJX 58 St. Augustine SFC-FL340
label: 126.350
point: N031.36.00.000,W080.36.00.000
label: ZJX 68 States FL240-FL340
label: 126.125
point: N033.06.00.000,W078.12.00.000
label: ZJX 52 Metta SFC-FL360
label: 135.050
point: N030.58.31.427,W078.29.23.313
label: ZJX 35 Torry SFC-FL360
label: 134.850
point: N035.24.00.000,W080.54.00.000
label: ZTL 33 Charlotte FL240-FL340
label: 124.425
point: N034.36.00.000,W082.30.00.000
label: ZTL 34 Georgia
label: 120.425
point: N033.18.00.000,W082.42.00.000
label: ZTL 20 Dublin FL240-FL340
label: 126.425
point: N032.18.00.000,W083.36.00.000
label: ZTL 22 Macon
label: 119.375
point: N035.10.42.464,W079.01.23.785
label: ZDC 36 Raleigh FL240+
label: 118.925
point: N035.01.21.031,W077.47.25.827
label: ZDC 09 Dixon SFC-UNL
label: 118.825
point: N029.51.52.603,W077.40.24.547
label: ZMA 19 Nucar SFC-UNL
label: 123.675
point: N029.53.26.970,W078.20.03.459
label: ZMA 18 Adoor SFC-UNL
label: 134.350
point: N029.55.38.951,W079.10.10.210
label: ZMA 17 Bgdog SFC-UNL
label: 128.650
```

## Low sectors (SFC-FL230, North/West Area)

The East Area has no low sectors. The lows below belong to the North Area (71-74, 54) and the West Area (29).

Arrivals go to the low sector descending to FL240 or per the STAR. Departures come up from the low sector climbing to FL230.

```videomap Low sectors and approach controls
file: videomaps/ZJX-stars.mappack
map: ZJX LOW TEST
map: State Lines
width: 100%
extent: N035.30.00.000,W083.35.60.000 N030.11.60.000,W077.35.60.000

polygon: N032.07.04.297,W083.33.39.550 N032.06.58.028,W083.30.00.166 N032.26.50.006,W082.38.45.010 N032.17.18.071,W082.12.08.366 N032.17.48.726,W082.11.39.033 N032.01.17.620,W081.59.44.455 N031.23.19.205,W082.00.14.198 N031.00.11.974,W081.46.50.768 N030.48.04.295,W081.42.08.093 N030.35.55.667,W081.54.46.256 N030.47.22.762,W082.37.55.708 N030.36.55.908,W082.37.55.708 N030.36.55.908,W083.35.37.951
polygon: N030.36.55.908,W082.37.55.708 N030.47.22.762,W082.37.55.708 N030.35.55.724,W081.54.46.469 N030.28.39.389,W081.59.14.680 N030.12.00.000,W081.58.51.200 N030.12.00.000,W083.24.52.208 N030.23.12.264,W083.33.39.618 N030.36.55.908,W083.35.41.011
polygon: N032.19.19.716,W082.10.11.967 N032.33.45.000,W081.56.00.002 N032.54.00.994,W081.50.29.015 N033.32.02.417,W081.50.48.873 N033.08.25.001,W080.53.17.048 N033.00.06.275,W080.18.34.070 N032.45.06.620,W080.02.12.109 N032.43.26.494,W079.45.20.380 N032.37.35.821,W079.32.56.468 N032.30.25.835,W079.08.54.267 N031.25.50.709,W079.27.22.270 N032.04.29.935,W081.09.39.006 N032.01.08.592,W081.59.37.947 N032.17.48.726,W082.11.39.033
polygon: N033.30.47.614,W080.30.28.235 N033.39.52.945,W080.21.02.851 N033.40.42.481,W079.40.52.561 N034.34.01.350,W079.11.22.631 N034.27.32.468,W078.44.20.314 N033.58.00.743,W078.06.38.804 N032.20.26.693,W078.35.24.702 N032.37.35.821,W079.32.56.468 N032.43.26.494,W079.45.20.380 N032.45.06.620,W080.02.12.109 N033.00.06.275,W080.18.34.070 N033.06.21.673,W080.44.20.715
polygon: N034.43.27.826,W080.30.28.235 N034.51.12.146,W080.09.08.712 N034.51.12.146,W079.55.45.282 N034.43.03.367,W079.44.50.633 N034.35.04.071,W079.13.24.085 N034.33.57.921,W079.11.24.529 N033.40.42.481,W079.40.52.561 N033.39.52.945,W080.21.02.851
polygon: N033.53.20.000,W081.50.59.993 N033.59.07.004,W081.48.15.995 N034.17.41.542,W081.34.17.186 N034.43.27.826,W080.30.28.235 N033.39.52.945,W080.21.02.851 N033.30.47.614,W080.30.28.235 N033.06.20.401,W080.44.21.437 N033.08.25.001,W080.53.17.048 N033.32.02.417,W081.50.48.873
polygon: N031.59.56.404,W079.17.44.246 N031.31.09.351,W077.36.00.000 N030.12.00.000,W077.36.00.000 N030.12.00.000,W079.47.35.310 N030.34.42.240,W079.41.28.842 N030.34.42.289,W079.41.46.519
polygon: N033.34.50.377,W077.36.00.000 N031.31.09.351,W077.36.00.000 N031.59.56.404,W079.17.44.246 N032.30.58.514,W079.08.26.304 N033.50.15.349,W078.23.18.449 N033.50.15.349,W078.08.25.728 N033.58.07.425,W078.06.55.929
polygon: N032.04.29.935,W081.09.39.006 N031.25.50.709,W079.27.22.270 N030.35.07.055,W079.41.52.080 N030.35.07.055,W080.57.44.867 N030.32.59.911,W081.20.23.332 N030.33.30.978,W081.20.26.239 N030.32.54.400,W081.20.24.154 N030.33.30.978,W081.21.40.615 N030.32.01.825,W081.57.10.244 N030.35.55.724,W081.54.46.469 N030.48.04.295,W081.42.08.093 N031.00.11.974,W081.46.50.768 N031.23.19.205,W082.00.14.198 N032.01.08.147,W081.59.44.579
polygon: N035.23.00.006,W079.48.15.008 N035.30.00.000,W079.47.39.457 N035.30.00.000,W077.36.00.000 N033.35.21.857,W077.36.00.000 N033.50.30.001,W077.55.58.764 N033.50.31.006,W078.09.39.024 N033.59.53.952,W078.22.39.468 N034.09.30.424,W078.21.33.394 N034.26.39.995,W078.45.00.000 N034.25.29.996,W079.20.00.010 N034.50.59.993,W079.54.59.990 N034.51.20.002,W080.08.50.006 N035.06.30.002,W080.00.00.000
polygon: N033.30.30.006,W082.54.29.999 N033.00.00.000,W082.41.59.989 N032.53.15.004,W082.39.44.993 N032.37.15.002,W082.40.06.996 N032.27.08.615,W082.38.47.451 N032.16.40.004,W083.05.59.993 N032.44.00.002,W083.33.00.011 N032.47.26.844,W083.36.00.000 N033.27.29.104,W083.36.00.000
polygon: N032.37.15.002,W082.40.06.996 N032.53.15.004,W082.39.44.993 N033.00.00.000,W082.41.59.989 N033.30.30.047,W082.54.29.898 N034.03.14.994,W082.20.59.993 N033.53.45.087,W081.52.15.886 N033.32.27.323,W081.50.52.100 N033.32.26.833,W081.51.48.334 N033.32.02.461,W081.50.48.981 N032.54.04.223,W081.50.33.958 N032.33.37.667,W081.56.31.013 N032.17.37.584,W082.11.52.526 N032.27.02.551,W082.38.46.655
polygon: N035.15.18.004,W081.43.15.985 N035.17.59.996,W081.18.50.000 N035.06.52.002,W081.11.46.997 N034.26.00.002,W081.14.30.008 N034.18.07.632,W081.33.57.085 N033.53.52.458,W081.52.38.189 N034.03.14.994,W082.20.59.993 N034.15.42.998,W082.27.21.989 N034.20.41.003,W082.27.18.994 N034.29.52.998,W082.22.27.005 N034.50.20.004,W082.23.40.009 N035.06.59.994,W082.26.29.998 N035.20.16.998,W082.37.00.008 N035.14.13.006,W082.11.26.012
polygon: N035.19.26.994,W080.57.33.991 N035.30.00.000,W080.13.44.990 N035.30.00.000,W079.47.42.192 N035.23.00.006,W079.48.15.008 N035.06.30.002,W080.00.00.000 N034.51.20.002,W080.08.50.006 N034.44.51.004,W080.28.07.993 N034.26.00.002,W081.14.30.008 N035.06.52.002,W081.11.46.997 N035.09.09.000,W081.13.12.994
point: N031.33.00.000,W082.27.00.000
label: ZJX 29 Waycross SFC-FL230
label: 127.575
point: N030.28.49.915,W082.46.49.386
label: ZJX 77 Taylor SFC-FL230
label: 125.375
point: N032.45.00.000,W081.00.00.000
label: ZJX 73 Allendale SFC-FL230
label: 132.925
point: N033.15.00.000,W079.00.00.000
label: ZJX 74 Charleston SFC-FL230
label: 134.375
point: N034.27.00.000,W079.57.00.000
label: ZJX 71 Florence SFC-FL230
label: 133.450
point: N034.15.00.000,W081.09.00.000
label: ZJX 72 Columbia SFC-FL230
label: 124.700
point: N031.00.13.280,W078.35.08.951
label: ZJX 35 Torry SFC-FL360
label: 134.850
point: N032.59.41.164,W078.13.30.292
label: ZJX 52 Metta SFC-FL360
label: 135.050
point: N031.12.37.816,W080.42.10.832
label: ZJX 53 Brunswick SFC-090 / 54 Jekyll 100-FL230
label: 126.750 / 124.675
point: N034.45.20.453,W078.39.06.169
label: ZDC 09 Dixon
label: 118.825
point: N032.54.49.671,W083.08.19.958
label: ZTL 19 Sinca SFC-FL230
label: 123.950
point: N033.15.44.189,W082.19.17.286
label: ZTL 24 Augusta SFC-FL230
label: 128.100
point: N034.40.52.256,W081.48.18.555
label: ZTL 31 Unarm 110-FL230
point: N035.01.44.698,W080.38.00.286
label: ZTL 30 Locas 130-FL230
```

## Sector procedures

Each sector's general procedures (SOP chapters 4 and 5) and descent table. Only the sectors you are working are shown. From the SOP descent tables (5.1.2-5.6.2). BDRY means the boundary with the named sector.

::: if tcp:66
### 66 Aiken (FL240-FL340)

- AIT (ZTL LOA 6c): CLT departures via the ZJX climb shelf. The LOA sets no altitude or split condition, but it only matters when 72 and 66 are worked separately. ZTL 30 flashes 72, 72 flashes 66 right away, and ZTL switches the aircraft straight to you. If you haven't accepted by the ZTL / ZJX boundary, ZTL switches it to 72. In vice, 72 hands them to you normally; just take them.
- Has control for turns direct MAVRC from Columbia on CLT departures established on the BEAVY SID.
- Has control for speed increases from Columbia on CLT departures established on SIDs.
- States / Hunter have control for turns from Aiken / Ridgeway 20 NM north of the common boundary.
- To/from Alma / Moultrie: northbound ODD, southbound EVEN.
- RDU complex arrivals go via DMSTR (RNAV) or BUZZY.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| JAX | LUNNI# | BDRY AOB FL300 | Sector 68 boundary |
| MCO | GTOUT# / SNFLD# | - | Use the correct STAR for the landing direction |
| SAV | CANTR..PLZZZ | CANTR at FL240 | |
| RDU and satellites | DMSTR# | 20 NM south of JURDI at FL240 | 71 descends to the ZDC boundary: jets AOB FL210, props AOB 170 |
| RDU and satellites | BUZZY# | 20 NM south of TENNI at FL240 | |
| ATL | JJEDI# / SITTH# | AOB FL360 | Even altitude |

::: endif tcp:66

::: if tcp:65
### 65 Ridgeway (FL350+)

- RDU complex arrivals go via DMSTR (RNAV) or BUZZY.
- States / Hunter have control for turns from Aiken / Ridgeway 20 NM north of the common boundary.
- To/from Alma / Moultrie: northbound ODD, southbound EVEN.
- MCO arrivals via the STAR for the landing direction (SNFLD / GTOUT).

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| JAX | LUNNI# | FL350 | Descend on entering, hand off to 66 |
| MCO | GTOUT# / SNFLD# | - | Use the correct STAR for the landing direction |
| SAV | CANTR..PLZZZ | FL350 | Descend on entering, hand off to 66 |
| RDU and satellites | DMSTR# / BUZZY# | FL350 | Descend on entering, hand off to 66 |
| ATL | JJEDI# / SITTH# | AOB FL360 | Even altitude |

::: endif tcp:65

::: if tcp:47
### 47 Summer (FL240-FL340)

- States / Hunter have control for turns from Summer / Georgetown south of CHS.
- MCO arrivals via the STAR for the landing direction (SNFLD# / GTOUT#).
- May sequence arrivals for the DAB, JAX and F11 TRACONs.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| JAX | ESENT.LUNNI# | BDRY AOB FL300 | Sector 68 boundary |
| CLT | STOCR# / RASLN# | CRVET, CHRGR or SHLBI at FL240, or 40 NM south of FLO at FL240 | |
| CLT satellites | RASLN# | BDRY AOB FL240 | |

::: endif tcp:47

::: if tcp:48
### 48 Georgetown (FL350+)

- States / Hunter have control for turns from Summer / Georgetown south of CHS.
- MCO arrivals via the STAR for the landing direction (SNFLD# / GTOUT#).

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CLT | STOCR# / RASLN# | FL350 | Descend on entering, hand off to 47 |
| MCO | GTOUT# / SNFLD# | - | Use the correct STAR for the landing direction |

::: endif tcp:48

::: if tcp:50
### 50 Alma (FL240-FL340)

- AIT (ZTL LOA 6b): JAX arrivals on the OHDEA DUCHY transition, from ZTL 22. In effect only when the ZJX high and low are split. ZTL flashes 50, 50 flashes the low (79 Baxley) right away, and ZTL switches the aircraft straight to the low. If the low hasn't accepted by the 50 boundary, ZTL switches it to you. In vice they go from ZTL to 29 Waycross; if one is flashed to you, flash it straight to 29 and switch comms when it's accepted.
- Sets the sequence for ATL arrivals; route them via the advertised directional STAR.
- Give Lake City (78) 7 MIT regardless of altitude, and release turns and descent within 15 NM of the boundary for F11 arrivals.
- Between Green Cove, Alma and Lake City, and between Aiken and Alma: northbound ODD, southbound EVEN.
- To ZTL at ODD altitudes, from ZTL at EVEN (ZTL-ZJX LOA attachment C4).

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB | KYLEG.TTHOR# | KYLEG at FL240 | |
| JAX | OHDEA# | ILTAC at FL240 | |
| MCO | GRNCH# / LEESE# | BDRY AOB FL340 | Sector 78 boundary |
| MCO | HUNKR..BRKWL.JAFAR# | BDRY AOB FL300 | Sector 78 boundary |
| MLB | OMN.BITHO# | BDRY AOB FL340 | Sector 75 boundary |
| ORL / ISM | HUNKR..BRKWL.JAFAR# | BDRY AOB FL300 | Sector 78 boundary |
| ORL / ISM | KYLEG.TTHOR# | KYLEG at FL240 | |
| SFB | MMOSS.SHREK# | BDRY AOB FL260 | Sector 78 boundary |
| SFB | CYNTA..OCF.V159.LEESE | BDRY AOB FL260 | Sector 78 boundary |
| SFB | KYLEG.TTHOR# | KYLEG at FL240 | |
| ATL and satellites | - | BDRY AOB FL350 | Advertised directional STAR |
| TPA (turboprops only) | - | BDRY AOB FL260 | Sector 78 boundary |

::: endif tcp:50

::: if tcp:49
### 49 Moultrie (FL350+)

- AIT (ZTL LOA 6a): ATL arrivals on JJEDI / SITTH / WRGNZ. In effect only at or above FL350; below that it's a normal handoff. Hand them to ZTL 23, who flashes them through to ZTL 20. Switch comms to ZTL 20 once it's accepted (to ZTL 23 if ZTL 20 hasn't accepted by the border). In vice, just hand off to ZTL 23 and switch comms when it's accepted.
- Between Green Cove / Keystone, Alma / Moultrie and Lake City / Lawtey, and between Aiken / Ridgeway and Alma / Moultrie: northbound ODD, southbound EVEN.
- ATL arrivals via the advertised directional STAR.
- To ZTL at ODD altitudes, from ZTL at EVEN (ZTL-ZJX LOA attachment C4).

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| MCO | GRNCH# / LEESE# | FL350 | Descend on entering, hand off to 50 |
| MCO | HUNKR..BRKWL.JAFAR# | FL350 | Descend on entering, hand off to 50 |
| MLB | OMN.BITHO# | FL350 | Descend on entering, hand off to 50 |
| SFB | MMOSS.SHREK# / CYNTA..OCF.V159.LEESE / KYLEG.TTHOR# | FL350 | Descend on entering, hand off to 50 |
| ATL and satellites | JJEDI# / SITTH# | ATL west flow BDRY AOB FL350, east flow AOB FL370 | ZTL LOA; to ZTL 23 (see AIT above) |
| SRQ / VNC / LAL | KYYUU.LUBBR# | BDRY AOB FL380 | |

::: endif tcp:49

## LOA coordination

### Atlanta Center (ZTL)

- Either side may turn aircraft up to 15 degrees within 15 NM of the boundary.
- Don't clear aircraft past IISLY, ZJAYX, ISSZZ, THRTL, CABLO, BULZI, SHRKS or ENEME without coordination.
- Over ZJAYX: at or below FL410.
- On Q75, Q103, Q83 or Q69: don't clear past FISHO, GRONK, JUSEE or RYCKI without coordination.

### Washington Center (ZDC)

- Hand off at least 10 NM before the boundary. You can start the handoff up to 50 NM out.
- Have 10-15 MIT before any handoff.
- ZJX may clear aircraft direct ILM. ZDC may clear aircraft direct CRE and FLO.

## Altitude rules

- Between Aiken/Ridgeway and Alma/Moultrie: northbound ODD, southbound EVEN.
- ZTL: into ZJX EVEN, out of ZJX ODD. The exception is 66/65 with ZTL 20/23, which is into ZJX ODD, out EVEN.
- Anything entering 50/49 from the Atlanta side is EVEN.
- LOA caps: ATL arrivals AOB FL360 from 65; from 49 AOB FL350 (ATL west) or AOB FL370 (ATL east); RDU AOB FL330; OSPRI AOB FL270; CANTR AOB FL300.
- From ZDC: CHS/JZI via AMYLU AOB FL280 (speed control released); SAV via Q409 SESUE SOOOP AOB FL340; CAE/SSC AOB FL220 (to the low).
- Arrivals must be at FL240 before the low sector boundary unless the STAR says otherwise.

::: endif KFAY
::: endif tcp:66,tcp:65,tcp:47,tcp:48,tcp:50,tcp:49

::: if tcp:34,tcp:33,tcp:32,tcp:16,tcp:17,tcp:85,tcp:86
::: if KVPS
# ZJX Central Area

All seven Central Area sectors are consolidated on 34 Seminole by default. When more controllers join, 32, 33, 16 and 17 come off 34, 86 stays with 16, and 85 stays with 17.

Facility info sourced from the Virtual Jacksonville ARTCC (vZJX En Route SOP v1.4, effective 01/22/2026).

| Sector | Name | Altitudes | Freq |
|---|---|---|---|
| 32 | Ozark | UH FL370-UNL (over Seminole/Geneva) | 120.325 |
| 85 | Micanopy | UH FL350+ (over Perry) | 128.625 |
| 86 | Zephyr | UH FL350+ (over Mayo) | 128.425 |
| 34 | Seminole | HI FL240-FL360 | 128.075 |
| 33 | Geneva | HI FL240-FL360 | 125.050 |
| 17 | Perry | HI FL240-FL340 (17* shelf FL270-FL340) | 135.625 |
| 16 | Mayo | HI FL270-FL340 | 125.175 |

17 also owns the small 17* shelf south of Perry, FL270-FL340. Below FL270 under 16 and 17* belongs to the lows (88 Darbs, 14 Cedar Key, 15 Ocala, up to FL260).

## Running this scenario
This file works through thousands of predefined routes which contain AI specific actions along them. Instead of working a single sector all by yourself, you work it with 20+ AI controllers around you so you don't feel alone. Please note the following while running the scenario:
1. This file is not perfect. Aircraft routing can be messed up. If you see a handoff/pointout you dont like, don't take it.
2. All AI controller pointouts are assumed to be accepted. There is no functionality to reject it.
3. If you vector someone off course, vector them towards their route and tell them to proceed on course. Do not clear them direct. They will proceed back to their route without doing any weird turns, so long as you turn them towards their route.
4. Avoid giving shortcuts to aircraft. That will ruin the Ai automation.
5. If this briefing does not make sense, read the actual SOP/LOAs on the vZJX website: https://zjxartcc.org
6. Aircraft may not spawn instantly when you first load in. If you want to rush things, you can fast forward. Please note: if you do not take the handoff, the AI automation actions will still take affect.
7. Act promptly while controlling. The AI will literally do it for you if you do not take the handoff. For each sector you have around a ~1-2 minute buffer to accept it before the AI does something on their own.
8. Reference to point 1: Departure aircraft routes are completely hidden. It only shows the SID out of that airport. This is a vice limitation; it does not mean that they are messed up. They will still fly all the way to their destination: thus point 3 and 4.
9. These ZJX files are developed solely for historical traffic. Overflights are not counted.
10. The AI controllers only know when to climb/descend/handoff/pointout. They do not separate aircraft. You are prone to getting stacks / conflicts handed to you.
11. Automated Information Transfer (AIT) procedures are NOT simulated in vice. The AI controllers will hand the aircraft to you, which you shall handoff to the next sector and switch the comms promptly.
12. Descend via may not work with some arrival aircraft. In that case, use a crossing restriction.
13. Best practices: Handoff ASAP, pointout when necessary, use the ERAM predicted track lines, and read the procedures!!!!!!!!!!!!!!!!!!!!!!!!!!!!

## Ultra-high sectors and neighbors

```videomap Ultra-high sectors FL350 and above
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N032.30.00.000,W088.00.00.000 N027.30.00.000,W080.30.00.000

polygon: N031.45.45.002,W085.35.00.018 N031.32.00.016,W085.18.29.921 N031.40.52.524,W084.06.26.345 N031.40.52.525,W083.06.55.539 N030.56.13.575,W082.46.50.384 N030.27.26.461,W083.02.12.847 N030.24.26.856,W083.09.24.331 N030.17.23.151,W084.23.03.198 N030.27.00.104,W084.54.51.672 N030.42.55.044,W085.09.29.168 N031.42.11.411,W085.52.57.822
polygon: N030.17.23.150,W084.23.03.206 N030.24.11.251,W083.12.51.423 N029.33.14.285,W082.54.02.808 N029.33.31.295,W082.52.38.296 N029.31.48.096,W082.52.06.713 N029.10.28.474,W082.54.01.872 N028.56.10.082,W083.31.13.609 N029.02.13.469,W083.54.39.659 N029.42.26.280,W084.19.38.694 N029.50.49.736,W084.24.13.874 N030.01.21.518,W084.31.17.893 N030.27.09.122,W084.54.59.970
polygon: N029.17.10.972,W082.29.28.910 N029.21.30.413,W081.52.02.287 N029.30.34.643,W081.50.33.022 N028.59.25.346,W081.42.36.904 N028.11.05.996,W081.51.43.996 N027.57.00.004,W082.22.59.992 N027.57.00.004,W082.56.26.479 N028.24.00.000,W083.31.00.012 N028.33.13.511,W084.00.17.687 N028.45.21.733,W083.43.59.851 N029.02.13.470,W083.54.39.665 N028.56.10.082,W083.31.13.609 N029.10.28.474,W082.54.01.872 N029.32.31.157,W082.52.02.838
polygon: N031.54.28.938,W082.44.16.963 N032.09.26.852,W082.20.07.260 N032.30.00.000,W081.59.40.014 N032.30.00.000,W081.35.58.564 N032.23.04.567,W081.24.34.502 N032.01.40.483,W081.30.01.840 N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.32.931,W083.06.46.716
polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.30.32.546,W081.50.33.366 N029.21.30.413,W081.52.02.287 N029.17.10.972,W082.29.28.910 N029.32.49.544,W082.52.29.892 N030.24.11.946,W083.12.51.700
polygon: N030.27.48.891,W081.57.03.563 N030.49.09.239,W081.33.29.857 N030.33.41.410,W081.20.06.641 N030.34.56.035,W080.57.57.398 N030.34.50.379,W080.30.00.000 N028.56.50.738,W080.30.00.000 N028.53.59.978,W080.44.00.017 N028.43.39.993,W080.59.10.020 N028.21.14.398,W081.29.32.061 N028.51.47.542,W081.44.01.444 N028.59.25.423,W081.42.36.923 N029.30.32.973,W081.50.32.596 N030.11.53.470,W082.03.02.283
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N032.01.40.483,W081.30.01.840 N032.23.04.567,W081.24.34.502 N032.30.00.000,W081.15.27.358 N032.30.00.000,W080.30.00.000 N030.34.50.379,W080.30.00.000 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.543,W081.33.30.111
polygon: N030.21.51.488,W087.58.20.862 N030.30.59.998,W087.54.59.990 N030.38.01.494,W087.54.56.750 N030.40.59.110,W087.48.30.827 N030.41.29.494,W087.42.59.782 N030.57.22.196,W087.39.31.732 N031.16.51.205,W087.23.57.441 N031.29.30.001,W086.56.59.989 N031.42.11.411,W085.52.57.822 N030.42.55.051,W085.09.29.174 N030.01.21.518,W084.31.17.893 N029.50.49.736,W084.24.13.874 N029.42.26.271,W084.19.38.710 N029.42.19.634,W084.40.06.089 N029.41.08.552,W084.40.43.277 N029.38.52.811,W084.43.34.388 N029.32.57.044,W084.55.50.858 N029.32.11.738,W085.01.55.384 N029.32.31.157,W085.04.53.911 N029.36.49.946,W085.13.19.776 N029.36.30.542,W085.22.07.972 N029.38.07.544,W085.25.06.499 N029.55.46.423,W085.41.21.041 N029.58.01.787,W085.55.43.964 N029.58.01.787,W088.00.00.000 N030.17.15.148,W088.00.00.000
polygon: N029.58.01.787,W085.55.43.964 N029.55.46.423,W085.41.21.041 N029.38.07.544,W085.25.06.499 N029.36.30.542,W085.22.07.972 N029.36.49.946,W085.13.19.776 N029.32.31.157,W085.04.53.911 N029.32.11.738,W085.01.55.384 N029.32.57.044,W084.55.50.858 N029.38.52.811,W084.43.34.388 N029.41.08.552,W084.40.43.277 N029.42.19.634,W084.40.06.089 N029.42.26.096,W084.19.38.615 N028.45.21.731,W083.43.59.854 N028.33.10.584,W084.00.21.834 N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.02.39.844,W084.56.35.491 N027.30.00.000,W085.15.17.753 N027.30.00.000,W087.41.00.002 N028.08.29.998,W088.00.00.000 N029.58.01.787,W088.00.00.000
polygon: N031.54.50.000,W082.44.30.008 N031.40.59.995,W083.06.45.011 N031.40.59.995,W084.05.59.993 N031.37.39.997,W084.32.14.993 N032.30.00.000,W084.39.02.503 N032.30.00.000,W083.19.40.000
polygon: N031.37.39.997,W084.32.14.993 N031.31.59.999,W085.18.30.002 N031.45.45.004,W085.35.00.010 N031.29.30.001,W086.56.59.989 N031.16.50.002,W087.24.00.007 N031.31.15.002,W087.48.59.998 N031.31.09.591,W088.00.00.000 N032.30.00.000,W088.00.00.000 N032.30.00.000,W084.39.02.503
polygon: N028.09.44.690,W081.54.39.600 N028.21.00.997,W081.29.40.006 N028.44.01.702,W080.58.31.937 N027.30.00.000,W080.31.33.341 N027.30.00.000,W082.00.34.446 N028.01.29.811,W082.13.04.248
polygon: N028.54.08.658,W080.43.15.629 N028.56.50.371,W080.30.00.000 N027.30.00.000,W080.30.00.000 N027.30.00.000,W080.31.33.341 N028.44.01.702,W080.58.31.937 N028.53.19.515,W080.44.58.857
polygon: N027.56.59.644,W082.55.18.896 N027.56.59.646,W082.22.59.953 N028.01.29.812,W082.13.04.246 N027.30.00.000,W082.00.34.446 N027.30.00.000,W083.09.26.118 N027.45.12.800,W083.10.52.691
polygon: N027.39.16.196,W085.09.44.773 N027.30.45.479,W084.22.43.172 N027.30.00.000,W084.06.31.402 N027.30.00.000,W085.14.58.628
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N027.56.33.889,W082.55.53.380 N027.45.12.802,W083.10.52.694 N027.30.00.000,W083.09.26.119 N027.30.00.000,W084.06.31.416 N027.30.45.479,W084.22.43.172 N027.39.16.196,W085.09.44.773 N028.02.34.001,W084.56.36.010
point: N031.14.00.165,W084.13.40.814
label: 32 Ozark FL370-UNL
label: 120.325
point: N029.47.07.404,W083.40.16.284
label: 85 Micanopy FL350+
label: 128.625
point: N028.39.15.048,W082.49.27.416
label: 86 Zephyr FL350+
label: 128.425
point: N031.28.34.498,W082.18.11.205
label: ZJX 49 Moultrie FL350+
label: 133.300
point: N030.04.04.998,W082.32.33.061
label: ZJX 87 Lawtey FL350+
label: 132.825
point: N029.52.08.226,W081.13.22.382
label: ZJX 76 Keystone FL350+
label: 135.450
point: N031.44.21.207,W081.00.00.920
label: ZJX 67 Hunter FL350+
label: 132.425
point: N030.34.29.998,W086.28.16.520
label: ZJX 21 Enterprise FL350+
label: 135.125
point: N028.21.26.500,W086.07.44.026
label: ZJX 31 St. George FL370+
label: 134.175
point: N032.09.28.727,W083.49.13.375
label: ZTL 27 Hampton FL350+
label: 125.825
point: N032.07.52.501,W086.18.06.921
label: ZTL 08 Martin Lake FL350+
label: 125.875
point: N027.51.30.425,W081.40.53.711
label: ZMA 68 Sebring FL360+
label: 133.550
point: N028.23.53.010,W080.40.21.844
label: ZMA 02 Mndez FL360+
label: 119.825
point: N027.45.50.699,W082.36.21.629
label: ZMA 25 Fort Myers FL240+
label: 128.225
point: N027.35.00.838,W084.59.11.421
label: ZMA 89 Frosty SFC-UNL
label: 124.825
point: N028.01.26.848,W083.51.16.513
label: ZMA 08 Cigar SFC-UNL
label: 133.900
```

## High sectors and neighbors

```videomap High sectors
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N032.30.00.000,W088.00.00.000 N027.30.00.000,W080.30.00.000

polygon: N030.42.07.074,W083.49.34.630 N031.40.31.054,W084.09.20.412 N031.40.52.525,W084.06.26.334 N031.40.52.525,W083.06.55.530 N030.56.13.575,W082.46.50.384 N030.27.26.453,W083.02.12.851 N030.24.26.852,W083.09.24.340 N030.22.05.187,W083.34.32.464
polygon: N031.32.00.997,W085.18.21.857 N031.40.31.054,W084.09.20.412 N030.42.07.074,W083.49.34.630 N030.22.05.187,W083.34.32.464 N030.17.23.150,W084.23.03.206 N030.27.09.122,W084.54.59.970 N030.42.55.051,W085.09.29.174 N031.42.11.411,W085.52.57.822 N031.45.45.004,W085.35.00.010
polygon: N030.17.23.150,W084.23.03.206 N030.24.11.251,W083.12.51.423 N029.33.14.285,W082.54.02.808 N029.33.31.295,W082.52.38.296 N029.31.48.096,W082.52.06.713 N029.10.28.474,W082.54.01.872 N028.56.10.082,W083.31.13.609 N029.02.13.469,W083.54.39.659 N029.42.26.280,W084.19.38.694 N029.50.49.736,W084.24.13.874 N030.01.21.518,W084.31.17.893 N030.27.09.122,W084.54.59.970
polygon: N029.17.10.972,W082.29.28.910 N029.21.30.413,W081.52.02.287 N029.30.34.643,W081.50.33.022 N028.59.25.346,W081.42.36.904 N028.11.05.996,W081.51.43.996 N027.57.00.004,W082.22.59.992 N027.57.00.004,W082.56.26.479 N028.24.00.000,W083.31.00.012 N028.33.13.511,W084.00.17.687 N028.45.21.733,W083.43.59.851 N029.02.13.470,W083.54.39.665 N028.56.10.082,W083.31.13.609 N029.10.28.474,W082.54.01.872 N029.32.31.157,W082.52.02.838
polygon: N031.54.28.938,W082.44.16.963 N032.09.26.852,W082.20.07.260 N032.30.00.000,W081.59.40.014 N032.30.00.000,W081.35.58.564 N032.23.04.567,W081.24.34.502 N032.01.40.483,W081.30.01.840 N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.32.931,W083.06.46.716
polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.30.32.546,W081.50.33.366 N029.21.30.413,W081.52.02.287 N029.17.10.972,W082.29.28.910 N029.32.49.544,W082.52.29.892 N030.24.11.946,W083.12.51.700
polygon: N030.27.48.899,W081.57.03.560 N030.49.08.983,W081.33.30.139 N030.33.41.389,W081.20.06.709 N030.17.52.051,W081.19.36.937 N029.21.43.376,W081.16.08.638 N028.43.20.766,W080.59.35.888 N028.21.14.393,W081.29.32.068 N028.51.47.550,W081.44.01.448 N028.59.25.346,W081.42.36.904 N029.30.34.643,W081.50.33.022 N030.11.53.470,W082.03.02.283
polygon: N029.21.43.376,W081.16.08.638 N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.55.115,W080.58.13.774 N030.34.50.379,W080.30.00.000 N028.56.50.738,W080.30.00.000 N028.54.03.110,W080.43.54.466 N028.43.21.989,W080.59.36.416
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N032.01.40.483,W081.30.01.840 N032.23.04.567,W081.24.34.502 N032.30.00.000,W081.15.27.358 N032.30.00.000,W080.30.00.000 N030.34.50.379,W080.30.00.000 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.543,W081.33.30.111
polygon: N030.21.51.488,W087.58.20.862 N030.30.59.998,W087.54.59.990 N030.38.01.494,W087.54.56.750 N030.40.59.110,W087.48.30.827 N030.41.29.494,W087.42.59.782 N030.57.22.196,W087.39.31.732 N031.16.51.205,W087.23.57.441 N031.29.30.001,W086.56.59.989 N031.42.11.411,W085.52.57.822 N030.42.55.051,W085.09.29.174 N030.01.21.518,W084.31.17.893 N029.50.49.736,W084.24.13.874 N029.42.26.271,W084.19.38.710 N029.42.19.634,W084.40.06.089 N029.41.08.552,W084.40.43.277 N029.38.52.811,W084.43.34.388 N029.32.57.044,W084.55.50.858 N029.32.11.738,W085.01.55.384 N029.32.31.157,W085.04.53.911 N029.36.49.946,W085.13.19.776 N029.36.30.542,W085.22.07.972 N029.38.07.544,W085.25.06.499 N029.55.46.423,W085.41.21.041 N029.58.01.787,W085.55.43.964 N029.58.01.787,W088.00.00.000 N030.17.15.148,W088.00.00.000
polygon: N029.58.01.787,W085.55.43.964 N029.55.46.423,W085.41.21.041 N029.38.07.544,W085.25.06.499 N029.36.30.542,W085.22.07.972 N029.36.49.946,W085.13.19.776 N029.32.31.157,W085.04.53.911 N029.32.11.738,W085.01.55.384 N029.32.57.044,W084.55.50.858 N029.38.52.811,W084.43.34.388 N029.41.08.552,W084.40.43.277 N029.42.19.634,W084.40.06.089 N029.42.26.096,W084.19.38.615 N028.45.21.731,W083.43.59.854 N028.33.10.584,W084.00.21.834 N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.02.39.844,W084.56.35.491 N027.30.00.000,W085.15.17.753 N027.30.00.000,W087.41.00.002 N028.08.29.998,W088.00.00.000 N029.58.01.787,W088.00.00.000
polygon: N031.54.50.000,W082.44.30.008 N031.40.59.995,W083.06.45.011 N031.40.59.995,W084.05.59.993 N031.37.41.487,W084.32.15.177 N032.30.00.000,W084.39.02.499 N032.30.00.000,W083.19.40.000
polygon: N031.45.59.896,W085.34.47.332 N031.46.03.706,W085.35.21.993 N032.14.14.996,W086.08.30.012 N032.30.00.000,W086.15.28.155 N032.30.00.000,W084.39.02.503 N031.37.41.486,W084.32.15.186 N031.32.00.997,W085.18.21.857
polygon: N028.20.33.328,W081.30.41.360 N028.44.01.702,W080.58.31.937 N027.30.00.000,W080.31.33.341 N027.30.00.000,W081.06.20.303
polygon: N028.09.44.690,W081.54.39.600 N028.20.33.328,W081.30.41.360 N027.30.00.000,W081.06.20.303 N027.30.00.000,W082.00.34.446 N028.01.29.811,W082.13.04.248
polygon: N028.54.08.658,W080.43.15.629 N028.56.50.371,W080.30.00.000 N027.30.00.000,W080.30.00.000 N027.30.00.000,W080.31.33.341 N028.44.01.702,W080.58.31.937 N028.53.19.515,W080.44.58.857
polygon: N027.56.59.644,W082.55.18.896 N027.56.59.646,W082.22.59.953 N028.01.29.812,W082.13.04.246 N027.30.00.000,W082.00.34.446 N027.30.00.000,W083.09.26.118 N027.45.12.800,W083.10.52.691
polygon: N027.39.16.196,W085.09.44.773 N027.30.45.479,W084.22.43.172 N027.30.00.000,W084.06.31.402 N027.30.00.000,W085.14.58.628
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N027.56.33.889,W082.55.53.380 N027.45.12.802,W083.10.52.694 N027.30.00.000,W083.09.26.119 N027.30.00.000,W084.06.31.416 N027.30.45.479,W084.22.43.172 N027.39.16.196,W085.09.44.773 N028.02.34.001,W084.56.36.010
point: N031.18.16.494,W083.29.22.316
label: 33 Geneva FL240-FL360
label: 125.050
point: N031.07.40.223,W084.43.00.734
label: 34 Seminole FL240-FL360
label: 128.075
point: N029.50.37.324,W083.41.44.720
label: 17 Perry FL240-FL340
label: 135.625
point: N028.39.15.048,W082.49.27.416
label: 16 Mayo FL270-FL340
label: 125.175
point: N031.28.34.498,W082.18.11.205
label: ZJX 50 Alma FL240-FL340
label: 135.975
point: N030.16.48.500,W082.37.19.130
label: ZJX 78 Lake City FL240-FL340
label: 133.875
point: N029.52.09.071,W081.37.23.665
label: ZJX 75 Green Cove FL240-FL340
label: 127.475
point: N029.50.48.694,W080.53.57.866
label: ZJX 58 St. Augustine SFC-FL340
label: 126.350
point: N031.44.21.207,W081.00.00.920
label: ZJX 68 States FL240-FL340
label: 126.125
point: N030.34.29.998,W086.28.16.520
label: ZJX 11 Brewton FL240-FL340
label: 124.475
point: N028.21.26.500,W086.07.44.026
label: ZJX 30 Nepta SFC-FL360
label: 135.925
point: N032.09.28.727,W083.49.13.375
label: ZTL 22 Macon
label: 119.375
point: N032.05.38.603,W085.15.12.397
label: ZTL 10 LaGrange
label: 125.575
point: N027.57.44.286,W081.00.31.024
label: ZMA 65 Boyle FL240-FL350
label: 125.075
point: N027.47.28.335,W081.41.15.189
label: ZMA 64 Avon FL240-FL350
label: 126.525
point: N028.23.53.010,W080.40.21.844
label: ZMA 02 Mndez FL240-FL350
label: 119.825
point: N027.45.50.699,W082.36.21.629
label: ZMA 25 Fort Myers FL240+
label: 128.225
point: N027.35.00.838,W084.59.11.421
label: ZMA 89 Frosty SFC-UNL
label: 124.825
point: N028.01.26.848,W083.51.16.513
label: ZMA 08 Cigar SFC-UNL
label: 133.900
```

## Low sectors and approach controls

The Central Area has no low sectors. The lows below belong to the Gulf Area (14, 15, 77, 88) and the West Area (10, 12, 28, 29).

```videomap Low sectors and approach controls
file: videomaps/ZJX-stars.mappack
map: ZJX LOW TEST
map: State Lines
width: 100%
extent: N032.30.00.000,W088.00.00.000 N027.30.00.000,W080.30.00.000

polygon: N030.41.28.482,W087.43.16.746 N030.41.30.005,W087.43.00.001 N030.57.36.511,W087.39.08.244 N031.02.59.996,W087.35.20.004 N031.16.59.656,W087.23.52.097 N031.25.33.960,W087.17.35.698 N031.34.26.137,W086.30.26.942 N031.42.01.871,W085.53.14.967 N031.13.03.443,W085.31.55.657 N030.43.30.220,W085.40.21.526 N030.42.51.851,W085.09.51.476 N030.18.46.629,W084.46.47.785 N030.00.58.968,W084.31.40.224 N029.50.52.962,W084.24.13.874 N029.43.17.508,W084.19.51.511 N029.43.00.826,W084.20.20.472 N029.42.16.793,W084.19.53.506 N029.42.29.329,W084.39.54.911 N029.41.11.778,W084.40.46.985 N029.38.52.811,W084.43.30.655 N029.32.53.812,W084.55.54.566 N029.32.11.738,W085.01.47.942 N029.32.27.917,W085.04.46.470 N029.36.43.481,W085.13.03.958 N029.36.20.840,W085.22.03.302 N029.38.07.544,W085.24.54.414 N029.55.29.503,W085.41.26.617 N029.57.54.536,W085.55.56.982 N029.58.04.138,W088.00.00.000 N030.16.40.069,W088.00.00.000 N030.30.45.187,W087.54.45.572 N030.37.47.921,W087.54.45.572 N030.40.59.909,W087.48.18.742 N030.41.12.707,W087.43.21.176
polygon: N031.46.40.004,W085.29.40.006 N032.05.30.842,W083.47.52.339 N032.07.04.297,W083.33.39.550 N030.36.30.198,W083.35.37.222 N030.38.44.729,W084.02.10.626 N030.19.17.973,W084.47.18.431 N030.42.51.851,W085.09.51.476 N030.43.30.220,W085.40.21.526 N031.13.03.443,W085.31.55.657 N031.42.01.871,W085.53.14.967
polygon: N030.38.44.729,W084.02.10.626 N030.36.30.305,W083.35.38.652 N030.23.12.264,W083.33.39.618 N029.47.48.214,W083.05.53.239 N029.48.15.905,W082.53.59.071 N029.28.11.820,W082.53.59.071 N029.16.14.802,W084.02.10.748 N029.16.20.792,W084.04.00.577 N029.42.16.793,W084.19.53.506 N029.42.16.405,W084.19.16.313 N029.50.52.962,W084.24.13.874 N030.00.58.968,W084.31.40.224 N030.19.19.235,W084.47.15.502
polygon: N032.07.04.297,W083.33.39.550 N032.06.58.028,W083.30.00.166 N032.26.50.006,W082.38.45.010 N032.17.18.071,W082.12.08.366 N032.17.48.726,W082.11.39.033 N032.01.17.620,W081.59.44.455 N031.23.19.205,W082.00.14.198 N031.00.11.974,W081.46.50.768 N030.48.04.295,W081.42.08.093 N030.35.55.667,W081.54.46.256 N030.47.22.762,W082.37.55.708 N030.36.55.908,W082.37.55.708 N030.36.55.908,W083.35.37.951
polygon: N030.36.55.908,W082.37.55.708 N030.47.22.762,W082.37.55.708 N030.35.55.724,W081.54.46.469 N030.28.39.389,W081.59.14.680 N029.56.00.360,W081.58.28.655 N030.03.00.533,W082.17.05.932 N029.47.32.078,W082.40.09.602 N029.48.18.702,W082.53.59.485 N029.47.48.214,W083.05.53.239 N030.23.12.264,W083.33.39.618 N030.36.55.908,W083.35.41.011
polygon: N029.16.14.781,W084.02.10.350 N029.12.28.518,W082.53.01.460 N029.11.58.582,W082.52.59.552 N029.12.06.718,W082.52.36.420 N028.44.28.738,W082.42.53.273 N028.23.34.303,W082.39.39.859 N027.57.00.004,W082.39.25.027 N027.57.00.004,W082.56.29.998 N028.23.57.210,W083.30.44.798 N028.33.02.546,W084.01.07.809 N028.46.19.603,W083.45.37.490 N029.15.59.379,W084.03.47.463
polygon: N029.47.32.078,W082.40.09.602 N029.49.03.697,W082.37.53.064 N029.17.32.867,W082.30.44.248 N028.41.19.532,W082.21.48.611 N028.34.57.811,W081.47.14.733 N028.11.05.996,W081.51.43.996 N027.57.00.738,W082.23.10.457 N027.57.00.004,W082.39.25.027 N028.23.34.303,W082.39.39.859 N028.44.28.738,W082.42.53.273 N029.13.28.841,W082.53.05.305 N029.27.32.508,W082.53.59.071 N029.48.18.679,W082.53.59.071
polygon: N030.03.00.533,W082.17.05.932 N029.55.54.124,W081.58.12.074 N028.59.34.292,W081.42.08.093 N028.51.37.718,W081.43.56.997 N028.51.50.998,W081.44.03.008 N028.34.57.816,W081.47.14.762 N028.41.19.532,W082.21.48.611 N029.17.32.867,W082.30.44.248 N029.49.03.697,W082.37.53.064
polygon: N029.55.29.503,W081.58.00.304 N029.56.59.755,W081.58.30.050 N030.28.39.389,W081.59.14.680 N030.32.01.825,W081.57.10.244 N030.33.30.978,W081.21.40.615 N030.32.54.400,W081.20.24.154 N029.02.10.421,W081.15.13.788 N028.55.52.993,W081.13.29.636 N028.43.24.848,W080.59.30.397 N028.20.44.999,W081.30.00.000 N028.51.58.532,W081.43.52.241 N028.59.34.292,W081.42.08.093
polygon: N032.19.19.716,W082.10.11.967 N032.30.00.000,W081.59.41.539 N032.30.00.000,W080.30.00.000 N031.49.30.849,W080.30.00.000 N032.04.29.935,W081.09.39.006 N032.01.08.592,W081.59.37.947 N032.17.48.726,W082.11.39.033
polygon: N029.21.43.376,W081.16.08.638 N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.55.115,W080.58.13.774 N030.34.50.379,W080.30.00.000 N028.56.50.738,W080.30.00.000 N028.54.03.110,W080.43.54.466 N028.43.21.989,W080.59.36.416
polygon: N029.58.01.787,W085.55.43.964 N029.55.46.423,W085.41.21.041 N029.38.07.544,W085.25.06.499 N029.36.30.542,W085.22.07.972 N029.36.49.946,W085.13.19.776 N029.32.31.157,W085.04.53.911 N029.32.11.738,W085.01.55.384 N029.32.57.044,W084.55.50.858 N029.38.52.811,W084.43.34.388 N029.41.08.552,W084.40.43.277 N029.42.19.634,W084.40.06.089 N029.42.26.096,W084.19.38.615 N028.45.21.731,W083.43.59.854 N028.33.10.584,W084.00.21.834 N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.02.39.844,W084.56.35.491 N027.30.00.000,W085.15.17.753 N027.30.00.000,W087.41.00.002 N028.08.29.998,W088.00.00.000 N029.58.01.787,W088.00.00.000
polygon: N032.04.29.935,W081.09.39.006 N031.49.30.849,W080.30.00.000 N030.35.07.055,W080.30.00.000 N030.35.07.055,W080.57.44.867 N030.32.59.911,W081.20.23.332 N030.33.30.978,W081.20.26.239 N030.32.54.400,W081.20.24.154 N030.33.30.978,W081.21.40.615 N030.32.01.825,W081.57.10.244 N030.35.55.724,W081.54.46.469 N030.48.04.295,W081.42.08.093 N031.00.11.974,W081.46.50.768 N031.23.19.205,W082.00.14.198 N032.01.08.147,W081.59.44.579
polygon: N029.28.11.386,W082.54.01.549 N029.12.28.518,W082.53.01.460 N029.15.51.824,W083.55.09.404 N029.17.29.489,W083.55.04.078
polygon: N031.25.33.032,W087.17.43.278 N031.16.50.600,W087.24.01.045 N031.31.15.002,W087.48.59.998 N031.31.09.591,W088.00.00.000 N032.30.00.000,W088.00.00.000 N032.24.15.001,W086.25.45.008 N032.29.24.994,W086.15.09.997 N032.14.14.996,W086.08.30.012 N032.13.29.993,W085.56.49.992 N032.00.30.006,W085.41.44.992 N031.46.41.210,W085.29.41.058
polygon: N032.00.30.006,W085.41.44.992 N032.13.29.993,W085.56.49.992 N032.14.14.996,W086.08.30.012 N032.29.24.994,W086.15.09.997 N032.30.00.000,W086.15.05.653 N032.30.00.000,W084.39.01.624 N031.57.10.001,W084.34.45.012 N031.46.41.210,W085.29.41.058
polygon: N027.39.16.196,W085.09.44.773 N027.30.45.479,W084.22.43.172 N027.30.00.000,W084.06.31.402 N027.30.00.000,W085.14.58.628
polygon: N028.02.55.117,W083.04.05.136 N027.56.59.645,W082.56.26.513 N027.57.10.844,W082.22.18.857 N027.30.00.000,W082.15.30.539 N027.30.00.000,W083.09.26.118 N028.10.06.173,W083.13.16.898
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N028.10.06.301,W083.13.16.910 N027.30.00.000,W083.09.26.119 N027.30.00.000,W084.06.31.416 N027.30.45.479,W084.22.43.172 N027.39.16.196,W085.09.44.773 N028.02.34.001,W084.56.36.010
polygon: N028.23.43.073,W081.25.37.290 N028.28.56.345,W080.58.18.793 N028.31.08.911,W080.53.47.843 N028.08.05.424,W080.45.23.940 N028.07.07.201,W080.47.40.315 N028.07.07.201,W080.45.02.743 N027.30.00.000,W080.31.33.092 N027.30.00.000,W081.06.35.931 N027.35.12.995,W081.09.39.931 N027.44.16.800,W081.12.31.662 N027.44.16.800,W081.14.43.199 N027.59.50.708,W081.14.43.199
polygon: N028.43.08.191,W080.59.44.336 N028.54.07.491,W080.43.22.197 N028.56.50.371,W080.30.00.000 N027.30.00.000,W080.30.00.000 N027.30.00.000,W080.31.33.092 N028.31.08.911,W080.53.47.843 N028.30.30.679,W080.55.05.988
polygon: N027.57.17.508,W082.22.20.526 N028.21.00.997,W081.29.40.006 N028.22.43.860,W081.27.20.833 N028.23.32.550,W081.25.32.452 N027.59.50.708,W081.14.43.199 N027.44.16.800,W081.14.43.199 N027.44.16.800,W081.12.31.662 N027.35.12.995,W081.09.39.931 N027.30.00.000,W081.06.26.018 N027.30.00.000,W082.15.30.539
point: N030.48.00.000,W086.36.00.000
label: ZJX 10 Crestview SFC-FL230
label: 120.200
point: N031.33.00.000,W084.12.00.000
label: ZJX 12 Albany SFC-FL230
label: 125.750
point: N030.00.12.160,W083.53.27.591
label: ZJX 28 Tallahassee SFC-FL230
label: 127.800
point: N031.21.00.000,W082.27.00.000
label: ZJX 29 Waycross SFC-FL230
label: 127.575
point: N030.18.10.569,W082.43.22.938
label: ZJX 77 Taylor SFC-FL230
label: 125.375
point: N028.30.00.000,W082.54.00.000
label: ZJX 88 Darbs SFC-FL270
label: 128.050
point: N029.00.53.976,W082.37.32.425
label: ZJX 14 Cedar Key SFC-FL260
label: 135.750
point: N029.12.00.000,W082.06.00.000
label: ZJX 15 Ocala SFC-FL260
label: 133.325
point: N029.29.36.640,W081.33.35.441
label: ZJX 57 St. Johns SFC-FL230
label: 134.000
point: N032.11.21.044,W081.36.35.802
label: ZJX 73 Allendale SFC-FL230
label: 132.925
point: N029.50.48.694,W080.53.57.866
label: ZJX 58 St. Augustine SFC-FL340
label: 126.350
point: N028.43.03.796,W085.55.58.239
label: ZJX 30 Nepta SFC-FL360
label: 135.925
point: N031.14.30.567,W081.12.00.405
label: ZJX 53 Brunswick SFC-090 / 54 Jekyll 100-FL230
label: 126.750 / 124.675
point: N029.22.50.437,W083.09.06.954
label: ZJX 28 SFC-100 / 88 101-FL270
point: N031.53.22.036,W086.48.56.382
label: ZTL 14 Maxwell Low
label: 132.250
point: N032.12.27.234,W085.14.17.800
label: ZTL 09 Tiroe Low
label: 120.450
point: N027.35.00.838,W084.59.11.421
label: ZMA 89 Frosty SFC-UNL
label: 124.825
point: N027.43.29.826,W082.44.54.219
label: ZMA 07 Sarasota to FL270
label: 132.350
point: N028.01.26.848,W083.54.11.975
label: ZMA 08 Cigar SFC-UNL
label: 133.900
point: N027.54.38.834,W080.57.50.774
label: ZMA 22 Bairn to FL230
label: 133.475
point: N028.20.05.893,W080.39.39.468
label: ZMA 23 Stoop to FL230
label: 126.950
point: N027.55.44.361,W081.45.05.293
label: ZMA 67 Lakeland to FL230
label: 127.200
```

## Sector procedures

Each sector's general procedures (SOP chapters 4 and 5) and descent table. Only the sectors you are working are shown. From the SOP descent tables (4.1.2-4.7). BDRY means the boundary with the named sector.

::: if tcp:16
### 16 Mayo (FL270-FL340)

- Has control for right turns from Cedar Key on ZMA climbers that were pointed out to Cedar Key.
- CAMAN DTA departures filed via OSPRY DP / GDUNN: don't clear them past GDUNN.
- CAMAN DTA and TPA complex departures are released for turns to Mayo / Perry from Cedar Key / Darbs inside the climb corridor. Mayo / Perry coordinate if a turn takes the aircraft into other protected airspace.
- Between Central and Gulf sectors: northbound EVEN, southbound ODD.
- TRACON tops: F11 releases departures at 16,000 and DAB at 11,000.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB | - | FL270 | Descend on entering |
| JAX | TEBOW# | FL270 | Descend on entering |
| TLH | - | 17 boundary at FL270 | Hand off to 88 |
| PBI (DJT) | TTYLR# / VUUDU# | PIE / MOLIE at FL270 | |
| RSW | JOSFF# | ZMA BDRY at FL270 | |
| RSW | TYNEE# | OGGER at FL270 | |
| RSW | SHFTY# | INPIN AOB FL310 | |
| PGD | LUBBR# | BATTN AOB FL270 | |
| APF | ZEILR# | PIE AOB FL310 | ZMA boundary |

::: endif tcp:16

::: if tcp:17
### 17 Perry (FL240-FL340)

- Aircraft at FL240 filed higher are released for climb from Darbs inside the climb corridor.
- CAMAN DTA and TPA complex departures are released for turns to Mayo / Perry from Cedar Key / Darbs inside the climb corridor. Mayo / Perry coordinate if a turn takes the aircraft into other protected airspace.
- TRACON tops: F11 releases departures at 16,000 and DAB at 11,000.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB | GNV DCT | 45 NM NW of GNV at FL240 | |
| MCO | GRNCH# / JAFAR# | BDRY AOB FL270 | Sector 78 boundary |
| SFB | BITTE.SHREK# / OCF.V159.LEESE# | BDRY AOB FL240 | Sector 16 boundary |
| PIE / SRQ | BANGZ# | LALAA at FL270 | |
| RSW | TYNEE# | BDRY AOB FL350 | ZMA boundary |
| TPA | MAATY# | LEGGT at FL270 | |
| PGD | LUBBR# | AOB FL310 | Sector 16 boundary |
| PGD | PIKKR# | BDRY at FL270 | Sector 88 boundary |

::: endif tcp:17

::: if tcp:33
### 33 Geneva (FL240-FL360)

- AIT (ZTL LOA 6d): ECP / TLH arrivals from ZTL 10 / 22. In effect only when the ZJX high and low are split (worked by different controllers). ZTL flashes 33, you flash the low right away, and ZTL switches the aircraft straight to the low. If the low hasn't accepted by the ZTL / ZJX high boundary, ZTL switches it to you. When you work both, take it as a normal handoff. The LOA calls the low Sector 13, which isn't in the current SOP; use the low you would normally hand to (12 Albany or 28 Tallahassee).
- GNV arrivals: descend to cross the 78 boundary at or below FL240 and hand off to 78 Lake City (SOP 4.4.1). 78 hands them to 77 Taylor, and 77 hands them to GNV Approach.
- No sector-specific procedures in the SOP beyond the descent table.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB | GNV DCT | BDRY AOB FL240 | Sector 78 boundary |
| GNV | - | BDRY AOB FL240 | Sector 78 boundary, hand off to 78 |
| SFB | BITTE.SHREK# / OCF.V159.LEESE# | BDRY AOB FL240 | Sector 78 boundary |
| JAX | MARQO# | ZOOSS at FL240 | |
| MCO | GRNCH# | ISSZZ at FL290 | |
| ORL / ISM | JAFAR# / LEESE# | BDRY at FL270 | Sector 17 boundary |
| TPA | DADES# | Jets BDRY AOB FL310, props AOB FL270 | Sector 78 boundary |

::: endif tcp:33

::: if tcp:34
### 34 Seminole (FL240-FL360)

- AIT (ZTL LOA 6d): ECP / TLH arrivals from ZTL 10 / 22. In effect only when the ZJX high and low are split (worked by different controllers). ZTL flashes 34, you flash the low right away, and ZTL switches the aircraft straight to the low. If the low hasn't accepted by the ZTL / ZJX high boundary, ZTL switches it to you. When you work both, take it as a normal handoff. The LOA calls the low Sector 13, which isn't in the current SOP; use the low you would normally hand to (12 Albany or 28 Tallahassee).
- No sector-specific procedures in the SOP beyond the descent table.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB | GNV DCT | BDRY AOB FL240 | Sector 78 boundary |
| SFB | BITTE.SHREK# / OCF.V159.LEESE# | BDRY AOB FL240 | Sector 78 boundary |
| MCO / ORL / ISM | GRNCH# / JAFAR# | BDRY AOB FL270 | Sector 17 boundary |
| PNS / VPS | - | BDRY AOB FL240 | Sector 11 boundary |
| PNS | DEFUN | BDRY AOB FL300 | Sector 11 boundary |
| ATL | GNDLF# / HOBTT# | BDRY AOB FL340 | ZTL boundary |

::: endif tcp:34

::: if tcp:32
### 32 Ozark (FL370-UNL)

- Descend TPA and F11 arrivals as soon as practical and hand them to the right high sector.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| TPA | DADES# | FL370 | Descend as soon as practical |
| MCO | - | FL370 | Descend as soon as practical |
| PNS / VPS | - | FL370 | Descend as soon as practical |

::: endif tcp:32

::: if tcp:85
### 85 Micanopy (FL350+)

- Has control for turns and descents from Enterprise (21) on FMY / RSW / APF / MKY / PGD arrivals.
- No descent table in the SOP.

::: endif tcp:85

::: if tcp:86
### 86 Zephyr (FL350+)

- Aircraft to Green Cove / Keystone at or climbing to an EVEN altitude.
- Between Central and Gulf sectors: northbound EVEN, southbound ODD.
- No descent table in the SOP.

::: endif tcp:86

## LOA coordination

### Atlanta Center (ZTL)

- Either side may turn aircraft up to 15 degrees within 15 NM of the boundary.
- Don't clear aircraft past IISLY, ZJAYX, ISSZZ, THRTL, CABLO, BULZI, SHRKS or ENEME without coordination.
- Over ZJAYX: at or below FL410.

### Miami Center (ZMA): general

- On or east of Q77 / V267: northbound odd, southbound even.
- West of Q77 / V267: northbound even, southbound odd.
- Either side may turn aircraft up to 15 degrees within 15 NM of the boundary.
- Interim altitudes count as coordination.
- Accepting a handoff approves the altitude in the data block, climbing, descending or level.

### Miami Center (ZMA): traffic from ZMA

- Mayo and Zephyr have control for turns up to 20 degrees, 15 NM south of the boundary.
- Mayo and Zephyr have control for climb on RSW, FMY and PGD jet departures, 15 NM south of the boundary.
- Fort Myers High and Mayo / Zephyr may hand off at any altitude. The receiver coordinates any change.
- TLH arrivals: at or below FL340 at the boundary.
- JAX-area arrivals not routed over LAL: at or below FL310 at the boundary.
- SRQ and VNC departures come in at FL200. ZJX may turn them 20 degrees and climb to FL260, 20 NM south of PIE.

### Miami Center (ZMA): traffic to ZMA

- SHFTY arrivals: ZJX may clear them direct VALCH between 17,000 and FL230.
- SHFTY arrivals from Mayo: ZMA has control for lower south of WOSAK.

## Altitude rules

- Through the Central Area: northbound EVEN, southbound ODD (also between Central and Gulf sectors). Straight eastbound ODD, straight westbound EVEN.
- Between Alma/Moultrie and Lake City/Lawtey: northbound ODD, southbound EVEN. 78/87 change the parity when traffic crosses to or from Alma/Moultrie.
- ZTL: southbound from ZTL into 33/34/32 ODD. ATL arrivals AOB FL340 at the ZTL boundary (34).
- Aircraft at FL240 filed higher are released for climb from Darbs to Perry inside the climb corridor.
- CAMAN DTA departures filed via OSPRY/GDUNN must not be cleared past GDUNN.

::: endif KVPS
::: endif tcp:34,tcp:33,tcp:32,tcp:16,tcp:17,tcp:85,tcp:86

::: if tcp:68,tcp:58,tcp:57,tcp:75,tcp:67,tcp:76
::: if KEYW
# ZJX South Area

All six South Area sectors are consolidated on 68 States by default. When more controllers join, 58, 75 and 67 come off 68; 76 stays with 75 and 57 stays with 58.

Facility info sourced from the Virtual Jacksonville ARTCC (vZJX En Route SOP v1.4, effective 01/22/2026). Built for historical traffic.

| Sector | Name | Altitudes | Freq |
|---|---|---|---|
| 67 | Hunter | UH FL350+ (over States) | 132.425 |
| 76 | Keystone | UH FL350+ (over St. Augustine and Green Cove) | 135.450 |
| 68 | States | HI FL240-FL340 | 126.125 |
| 58 | St. Augustine | SFC-FL340 | 126.350 |
| 57 | St. Johns | LO SFC-FL230 | 134.000 |
| 75 | Green Cove | HI FL240-FL340 | 127.475 |

Below FL240 outside St. Augustine: 57 St. Johns (the area's own low) is under Green Cove, with 15 Ocala to its west. Under States are 53 Brunswick and 54 Jekyll, and 73 Allendale north of them. South of the area is ZMA.

## Running this scenario
This file works through thousands of predefined routes which contain AI specific actions along them. Instead of working a single sector all by yourself, you work it with 20+ AI controllers around you so you don't feel alone. Please note the following while running the scenario:
1. This file is not perfect. Aircraft routing can be messed up. If you see a handoff/pointout you dont like, don't take it.
2. All AI controller pointouts are assumed to be accepted. There is no functionality to reject it.
3. If you vector someone off course, vector them towards their route and tell them to proceed on course. Do not clear them direct. They will proceed back to their route without doing any weird turns, so long as you turn them towards their route.
4. Avoid giving shortcuts to aircraft. That will ruin the Ai automation.
5. If this briefing does not make sense, read the actual SOP/LOAs on the vZJX website: https://zjxartcc.org
6. Aircraft may not spawn instantly when you first load in. If you want to rush things, you can fast forward. Please note: if you do not take the handoff, the AI automation actions will still take affect.
7. Act promptly while controlling. The AI will literally do it for you if you do not take the handoff. For each sector you have around a ~1-2 minute buffer to accept it before the AI does something on their own.
8. Reference to point 1: Departure aircraft routes are completely hidden. It only shows the SID out of that airport. This is a vice limitation; it does not mean that they are messed up. They will still fly all the way to their destination: thus point 3 and 4.
9. These ZJX files are developed solely for historical traffic. Overflights are not counted.
10. The AI controllers only know when to climb/descend/handoff/pointout. They do not separate aircraft. You are prone to getting stacks / conflicts handed to you.
11. Automated Information Transfer (AIT) procedures are NOT simulated in vice. The AI controllers will hand the aircraft to you, which you shall handoff to the next sector and switch the comms promptly.
12. Descend via may not work with some arrival aircraft. In that case, use a crossing restriction.
13. Best practices: Handoff ASAP, pointout when necessary, use the ERAM predicted track lines, and read the procedures!!!!!!!!!!!!!!!!!!!!!!!!!!!!

## Ultra-high sectors and neighbors

```videomap Ultra-high sectors FL350 and above
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N033.10.00.000,W083.30.00.000 N027.50.00.000,W078.40.00.000

polygon: N030.27.48.891,W081.57.03.563 N030.49.09.239,W081.33.29.857 N030.33.41.402,W081.20.06.605 N030.34.56.035,W080.57.57.398 N030.34.42.240,W079.41.28.851 N029.49.36.107,W079.53.36.842 N029.48.34.432,W079.54.33.128 N029.48.17.643,W079.54.19.803 N029.01.30.009,W080.06.55.996 N028.54.03.095,W080.43.54.477 N028.43.39.993,W080.59.10.020 N028.21.14.398,W081.29.32.061 N028.51.47.542,W081.44.01.444 N028.59.25.423,W081.42.36.923 N029.30.32.973,W081.50.32.596 N030.11.53.470,W082.03.02.283
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N032.01.40.483,W081.30.01.840 N032.23.04.567,W081.24.34.502 N032.24.04.234,W081.23.38.720 N032.47.03.116,W080.51.54.295 N032.23.39.116,W080.13.31.861 N031.59.56.404,W079.17.44.246 N030.34.42.289,W079.41.46.519 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.543,W081.33.30.111
polygon: N032.51.25.834,W081.51.10.850 N032.53.24.396,W081.50.36.730 N033.10.00.000,W081.50.32.637 N033.10.00.000,W080.38.15.712 N032.47.17.181,W080.51.34.869 N032.24.04.234,W081.23.38.720 N032.23.04.567,W081.24.34.502 N032.40.57.967,W081.54.01.988
polygon: N033.10.00.000,W080.38.15.711 N033.10.00.000,W078.46.13.400 N032.30.58.514,W079.08.26.304 N031.59.56.404,W079.17.44.246 N032.23.39.116,W080.13.31.861 N032.46.58.096,W080.51.46.061
polygon: N031.54.28.938,W082.44.16.963 N032.09.26.852,W082.20.07.260 N032.33.45.000,W081.56.00.002 N032.40.50.776,W081.53.50.147 N032.23.04.567,W081.24.34.502 N032.01.40.483,W081.30.01.840 N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.32.931,W083.06.46.716
polygon: N031.40.52.525,W083.06.55.539 N030.56.13.575,W082.46.50.384 N030.27.26.461,W083.02.12.847 N030.24.26.856,W083.09.24.331 N030.22.31.589,W083.30.00.000 N031.40.52.525,W083.30.00.000
polygon: N029.17.10.972,W082.29.28.910 N029.21.30.413,W081.52.02.287 N029.30.34.643,W081.50.33.022 N028.59.25.346,W081.42.36.904 N028.11.05.996,W081.51.43.996 N027.57.00.004,W082.22.59.992 N027.57.00.004,W082.56.26.479 N028.23.12.964,W083.30.00.000 N028.56.38.395,W083.30.00.000 N029.10.28.474,W082.54.01.872 N029.32.31.157,W082.52.02.838
polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.30.32.546,W081.50.33.366 N029.21.30.413,W081.52.02.287 N029.17.10.972,W082.29.28.910 N029.32.49.544,W082.52.29.892 N030.24.11.946,W083.12.51.700
polygon: N030.34.41.788,W079.41.28.964 N030.34.58.862,W079.41.41.837 N031.59.56.402,W079.17.44.247 N032.30.58.505,W079.08.26.307 N033.10.00.000,W078.46.13.399 N033.10.00.000,W078.40.00.000 N030.08.38.142,W078.40.00.000 N030.12.00.974,W079.17.12.013 N029.49.36.099,W079.53.36.844
polygon: N032.53.29.998,W081.50.37.007 N032.33.45.000,W081.56.00.002 N032.26.00.002,W082.03.59.998 N032.17.30.005,W082.11.59.989 N032.10.00.005,W082.20.00.010 N031.54.50.000,W082.44.30.008 N032.40.20.002,W083.30.00.000 N033.10.00.000,W083.30.00.000 N033.10.00.000,W081.50.43.346
polygon: N028.09.44.690,W081.54.39.600 N028.21.00.997,W081.29.40.006 N028.44.01.702,W080.58.31.937 N027.50.00.000,W080.38.50.632 N027.50.00.000,W082.08.30.558 N028.01.29.811,W082.13.04.248
polygon: N027.59.36.877,W079.02.47.746 N030.08.31.517,W078.40.54.091 N030.08.26.288,W078.40.00.000 N027.50.00.000,W078.40.00.000 N027.50.00.000,W078.45.13.142
polygon: N028.54.08.658,W080.43.15.629 N029.00.37.959,W080.11.14.376 N028.24.36.130,W079.34.21.709 N028.01.16.176,W079.02.30.880 N027.50.00.000,W079.05.51.522 N027.50.00.000,W080.38.50.632 N028.44.01.702,W080.58.31.937 N028.53.19.515,W080.44.58.857
polygon: N029.03.18.997,W080.06.26.006 N029.49.23.794,W079.53.56.147 N030.11.59.811,W079.17.02.926 N030.08.31.517,W078.40.54.091 N028.01.16.176,W079.02.30.880 N028.24.36.130,W079.34.21.709 N029.00.37.959,W080.11.14.376 N029.01.29.684,W080.06.55.825
polygon: N027.56.59.644,W082.55.18.896 N027.56.59.646,W082.22.59.953 N028.01.29.812,W082.13.04.246 N027.50.00.000,W082.08.30.557 N027.50.00.000,W083.04.33.278
polygon: N028.09.29.737,W083.12.30.259 N027.56.33.889,W082.55.53.380 N027.50.00.000,W083.04.33.475 N027.50.00.000,W083.30.00.000 N028.23.12.506,W083.30.00.000
point: N029.42.50.496,W080.54.54.599
label: 76 Keystone FL350+
label: 135.450
point: N031.34.30.000,W080.29.03.462
label: 67 Hunter FL350+
label: 132.425
point: N032.50.00.000,W081.11.00.000
label: ZJX 65 Ridgeway FL350+
label: 134.975
point: N032.34.00.000,W080.00.00.000
label: ZJX 48 Georgetown FL350+
label: 133.625
point: N032.06.00.000,W081.38.00.000
label: ZJX 49 Moultrie FL350+
label: 133.300
point: N031.15.05.209,W083.13.00.581
label: ZJX 32 Ozark FL370-UNL
label: 120.325
point: N028.56.00.000,W081.53.00.000
label: ZJX 86 Zephyr FL350+
label: 128.425
point: N029.51.00.000,W082.12.00.000
label: ZJX 87 Lawtey FL350+
label: 132.825
point: N031.11.00.000,W079.19.00.000
label: ZJX 51 Knemo FL370+
label: 120.125
point: N032.26.26.843,W082.33.12.630
label: ZTL 23 Clark Hill FL350+
label: 124.325
point: N028.11.00.000,W081.28.00.000
label: ZMA 68 Sebring FL360+
label: 133.550
point: N028.25.57.278,W078.49.06.572
label: ZMA 18 Adoor SFC-UNL
label: 134.350
point: N028.42.00.000,W080.29.00.000
label: ZMA 02 Mndez FL360+
label: 119.825
point: N029.23.00.000,W079.49.00.000
label: ZMA 17 Bgdog SFC-UNL
label: 128.650
point: N027.53.29.822,W082.34.54.946
label: ZMA 25 Fort Myers FL240+
label: 128.225
point: N028.00.30.409,W083.17.44.326
label: ZMA 08 Cigar SFC-UNL
label: 133.900
```

## High sectors and neighbors

```videomap High sectors
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N033.10.00.000,W083.30.00.000 N027.50.00.000,W078.40.00.000

polygon: N030.27.48.899,W081.57.03.560 N030.49.08.983,W081.33.30.139 N030.33.41.389,W081.20.06.709 N030.17.52.051,W081.19.36.937 N029.21.43.376,W081.16.08.638 N028.43.20.766,W080.59.35.888 N028.21.14.393,W081.29.32.068 N028.51.47.550,W081.44.01.448 N028.59.25.346,W081.42.36.904 N029.30.34.643,W081.50.33.022 N030.11.53.470,W082.03.02.283
polygon: N029.21.43.376,W081.16.08.638 N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.55.115,W080.58.13.774 N030.34.42.292,W079.41.47.427 N030.33.32.430,W079.41.47.622 N029.49.36.099,W079.53.36.844 N029.48.34.214,W079.54.33.678 N029.48.29.607,W079.54.16.571 N029.01.30.000,W080.06.55.998 N028.54.03.110,W080.43.54.466 N028.43.21.989,W080.59.36.416
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N032.01.40.483,W081.30.01.840 N032.23.04.567,W081.24.34.502 N032.24.04.234,W081.23.38.720 N032.47.03.116,W080.51.54.295 N032.23.39.116,W080.13.31.861 N031.59.56.404,W079.17.44.246 N030.34.42.289,W079.41.46.519 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.543,W081.33.30.111
polygon: N032.51.25.834,W081.51.10.850 N032.53.24.396,W081.50.36.730 N033.10.00.000,W081.50.32.637 N033.10.00.000,W080.38.15.712 N032.47.17.181,W080.51.34.869 N032.24.04.234,W081.23.38.720 N032.23.04.567,W081.24.34.502 N032.40.57.967,W081.54.01.988
polygon: N033.10.00.000,W080.38.15.711 N033.10.00.000,W078.46.13.400 N032.30.58.514,W079.08.26.304 N031.59.56.404,W079.17.44.246 N032.23.39.116,W080.13.31.861 N032.46.58.096,W080.51.46.061
polygon: N031.54.28.938,W082.44.16.963 N032.09.26.852,W082.20.07.260 N032.33.45.000,W081.56.00.002 N032.40.50.776,W081.53.50.147 N032.23.04.567,W081.24.34.502 N032.01.40.483,W081.30.01.840 N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.32.931,W083.06.46.716
polygon: N031.40.52.525,W083.06.55.530 N030.56.13.575,W082.46.50.384 N030.27.26.453,W083.02.12.851 N030.24.26.852,W083.09.24.340 N030.22.31.587,W083.30.00.000 N031.40.52.525,W083.30.00.000
polygon: N029.17.10.972,W082.29.28.910 N029.21.30.413,W081.52.02.287 N029.30.34.643,W081.50.33.022 N028.59.25.346,W081.42.36.904 N028.11.05.996,W081.51.43.996 N027.57.00.004,W082.22.59.992 N027.57.00.004,W082.56.26.479 N028.23.12.964,W083.30.00.000 N028.56.38.395,W083.30.00.000 N029.10.28.474,W082.54.01.872 N029.32.31.157,W082.52.02.838
polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.30.32.546,W081.50.33.366 N029.21.30.413,W081.52.02.287 N029.17.10.972,W082.29.28.910 N029.32.49.544,W082.52.29.892 N030.24.11.946,W083.12.51.700
polygon: N031.59.56.404,W079.17.44.246 N032.30.58.514,W079.08.26.304 N033.10.00.000,W078.46.13.400 N033.10.00.000,W078.40.00.000 N031.49.15.789,W078.40.00.000
polygon: N031.59.56.404,W079.17.44.246 N031.49.15.789,W078.40.00.000 N030.08.38.142,W078.40.00.000 N030.12.00.997,W079.17.12.001 N029.49.36.099,W079.53.36.844 N030.34.42.240,W079.41.28.842 N030.34.42.289,W079.41.46.519
polygon: N032.53.29.998,W081.50.37.007 N032.37.59.119,W081.54.50.737 N032.33.14.921,W081.56.31.051 N032.10.00.005,W082.20.00.010 N031.54.50.000,W082.44.30.008 N032.40.20.002,W083.30.00.000 N033.10.00.000,W083.30.00.000 N033.10.00.000,W081.50.43.346
polygon: N028.20.33.328,W081.30.41.360 N028.44.01.702,W080.58.31.937 N027.50.00.000,W080.38.50.632 N027.50.00.000,W081.15.58.305
polygon: N028.09.44.690,W081.54.39.600 N028.20.33.328,W081.30.41.360 N027.50.00.000,W081.15.58.305 N027.50.00.000,W082.08.30.558 N028.01.29.811,W082.13.04.248
polygon: N027.59.36.877,W079.02.47.746 N030.08.31.517,W078.40.54.091 N030.08.26.288,W078.40.00.000 N027.50.00.000,W078.40.00.000 N027.50.00.000,W078.45.13.142
polygon: N028.54.08.658,W080.43.15.629 N029.00.37.959,W080.11.14.376 N028.24.36.130,W079.34.21.709 N028.01.16.176,W079.02.30.880 N027.50.00.000,W079.05.51.522 N027.50.00.000,W080.38.50.632 N028.44.01.702,W080.58.31.937 N028.53.19.515,W080.44.58.857
polygon: N029.03.18.997,W080.06.26.006 N029.49.23.794,W079.53.56.147 N030.11.59.811,W079.17.02.926 N030.08.31.517,W078.40.54.091 N028.01.16.176,W079.02.30.880 N028.24.36.130,W079.34.21.709 N029.00.37.959,W080.11.14.376 N029.01.29.684,W080.06.55.825
polygon: N027.56.59.644,W082.55.18.896 N027.56.59.646,W082.22.59.953 N028.01.29.812,W082.13.04.246 N027.50.00.000,W082.08.30.557 N027.50.00.000,W083.04.33.278
polygon: N028.09.29.737,W083.12.30.259 N027.56.33.889,W082.55.53.380 N027.50.00.000,W083.04.33.475 N027.50.00.000,W083.30.00.000 N028.23.12.506,W083.30.00.000
point: N029.43.21.500,W081.35.45.793
label: 75 Green Cove FL240-FL340
label: 127.475
point: N029.35.40.000,W080.37.18.498
label: 58 St. Augustine SFC-FL340
label: 126.350
point: N031.34.30.000,W080.29.03.462
label: 68 States FL240-FL340
label: 126.125
point: N032.50.00.000,W081.11.00.000
label: ZJX 66 Aiken FL240-FL340
label: 127.875
point: N032.34.00.000,W080.00.00.000
label: ZJX 47 Summer FL240-FL340
label: 124.075
point: N032.06.00.000,W081.38.00.000
label: ZJX 50 Alma FL240-FL340
label: 135.975
point: N031.15.05.210,W083.13.00.579
label: ZJX 33 Geneva FL240-FL360
label: 125.050
point: N028.56.00.000,W081.53.00.000
label: ZJX 16 Mayo FL270-FL340
label: 125.175
point: N029.51.00.000,W082.12.00.000
label: ZJX 78 Lake City FL240-FL340
label: 133.875
point: N032.07.00.000,W079.07.00.000
label: ZJX 52 Metta SFC-FL360
label: 135.050
point: N031.02.00.000,W079.20.00.000
label: ZJX 35 Torry SFC-FL360
label: 134.850
point: N032.26.26.843,W082.33.12.630
label: ZTL 20 Dublin FL240-FL340
label: 126.425
point: N028.22.00.000,W081.11.00.000
label: ZMA 65 Boyle FL240-FL350
label: 125.075
point: N028.15.00.000,W081.39.00.000
label: ZMA 64 Avon FL240-FL350
label: 126.525
point: N028.25.57.278,W078.49.06.572
label: ZMA 18 Adoor SFC-UNL
label: 134.350
point: N028.42.00.000,W080.29.00.000
label: ZMA 02 Mndez FL240-FL350
label: 119.825
point: N029.23.00.000,W079.49.00.000
label: ZMA 17 Bgdog SFC-UNL
label: 128.650
point: N027.53.29.822,W082.34.54.946
label: ZMA 25 Fort Myers FL240+
label: 128.225
point: N028.00.30.409,W083.17.44.326
label: ZMA 08 Cigar SFC-UNL
label: 133.900
```

## Low sectors

```videomap Low sectors
file: videomaps/ZJX-stars.mappack
map: ZJX LOW TEST
map: State Lines
width: 100%
extent: N033.10.00.000,W083.30.00.000 N027.50.00.000,W078.40.00.000

polygon: N029.55.29.503,W081.58.00.304 N029.56.59.755,W081.58.30.050 N030.28.39.389,W081.59.14.680 N030.32.01.825,W081.57.10.244 N030.33.30.978,W081.21.40.615 N030.32.54.400,W081.20.24.154 N029.02.10.421,W081.15.13.788 N028.55.52.993,W081.13.29.636 N028.43.24.848,W080.59.30.397 N028.20.44.999,W081.30.00.000 N028.51.58.532,W081.43.52.241 N028.59.34.292,W081.42.08.093
polygon: N029.21.43.376,W081.16.08.638 N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.55.115,W080.58.13.774 N030.34.42.292,W079.41.47.427 N030.33.32.430,W079.41.47.622 N029.49.36.099,W079.53.36.844 N029.48.34.214,W079.54.33.678 N029.48.29.607,W079.54.16.571 N029.01.30.000,W080.06.55.998 N028.54.03.110,W080.43.54.466 N028.43.21.989,W080.59.36.416
polygon: N032.07.07.496,W083.29.36.136 N032.26.50.006,W082.38.45.010 N032.17.18.071,W082.12.08.366 N032.17.48.726,W082.11.39.033 N032.01.17.620,W081.59.44.455 N031.23.19.205,W082.00.14.198 N031.00.11.974,W081.46.50.768 N030.48.04.295,W081.42.08.093 N030.35.55.667,W081.54.46.256 N030.47.22.762,W082.37.55.708 N030.36.55.908,W082.37.55.708 N030.36.55.908,W083.30.00.000 N032.06.58.094,W083.30.00.000
polygon: N030.36.55.908,W082.37.55.708 N030.47.22.762,W082.37.55.708 N030.35.55.724,W081.54.46.469 N030.28.39.389,W081.59.14.680 N029.56.00.360,W081.58.28.655 N030.03.00.533,W082.17.05.932 N029.47.32.078,W082.40.09.602 N029.48.18.702,W082.53.59.485 N029.47.48.214,W083.05.53.239 N030.18.32.328,W083.30.00.000 N030.36.55.908,W083.30.00.000
polygon: N029.12.28.518,W082.53.01.460 N029.11.58.582,W082.52.59.552 N029.12.06.718,W082.52.36.420 N028.44.28.738,W082.42.53.273 N028.23.34.303,W082.39.39.859 N027.57.00.004,W082.39.25.027 N027.57.00.004,W082.56.29.998 N028.23.21.483,W083.30.00.000 N029.14.29.508,W083.30.00.000
polygon: N029.47.32.078,W082.40.09.602 N029.49.03.697,W082.37.53.064 N029.17.32.867,W082.30.44.248 N028.41.19.532,W082.21.48.611 N028.34.57.811,W081.47.14.733 N028.11.05.996,W081.51.43.996 N027.57.00.738,W082.23.10.457 N027.57.00.004,W082.39.25.027 N028.23.34.303,W082.39.39.859 N028.44.28.738,W082.42.53.273 N029.13.28.841,W082.53.05.305 N029.27.32.508,W082.53.59.071 N029.48.18.679,W082.53.59.071
polygon: N030.03.00.533,W082.17.05.932 N029.55.54.124,W081.58.12.074 N028.59.34.292,W081.42.08.093 N028.51.37.718,W081.43.56.997 N028.51.50.998,W081.44.03.008 N028.34.57.816,W081.47.14.762 N028.41.19.532,W082.21.48.611 N029.17.32.867,W082.30.44.248 N029.49.03.697,W082.37.53.064
polygon: N032.19.19.716,W082.10.11.967 N032.33.45.000,W081.56.00.002 N032.54.00.994,W081.50.29.015 N033.10.00.000,W081.50.37.362 N033.10.00.000,W080.57.08.399 N033.08.25.001,W080.53.17.048 N033.00.06.275,W080.18.34.070 N032.45.06.620,W080.02.12.109 N032.43.26.494,W079.45.20.380 N032.37.35.821,W079.32.56.468 N032.30.25.835,W079.08.54.267 N031.25.50.709,W079.27.22.270 N032.04.29.935,W081.09.39.006 N032.01.08.592,W081.59.37.947 N032.17.48.726,W082.11.39.033
polygon: N033.10.00.000,W080.42.16.731 N033.10.00.000,W078.40.00.000 N032.21.48.772,W078.40.00.000 N032.37.35.821,W079.32.56.468 N032.43.26.494,W079.45.20.380 N032.45.06.620,W080.02.12.109 N033.00.06.275,W080.18.34.070 N033.06.21.673,W080.44.20.715
polygon: N031.59.56.404,W079.17.44.246 N031.49.15.789,W078.40.00.000 N030.08.38.142,W078.40.00.000 N030.12.00.997,W079.17.12.001 N029.49.36.099,W079.53.36.844 N030.34.42.240,W079.41.28.842 N030.34.42.289,W079.41.46.519
polygon: N032.04.29.935,W081.09.39.006 N031.25.50.709,W079.27.22.270 N030.35.07.055,W079.41.52.080 N030.35.07.055,W080.57.44.867 N030.32.59.911,W081.20.23.332 N030.33.30.978,W081.20.26.239 N030.32.54.400,W081.20.24.154 N030.33.30.978,W081.21.40.615 N030.32.01.825,W081.57.10.244 N030.35.55.724,W081.54.46.469 N030.48.04.295,W081.42.08.093 N031.00.11.974,W081.46.50.768 N031.23.19.205,W082.00.14.198 N032.01.08.147,W081.59.44.579
polygon: N027.59.36.877,W079.02.47.746 N030.08.31.517,W078.40.54.091 N030.08.26.288,W078.40.00.000 N027.50.00.000,W078.40.00.000 N027.50.00.000,W078.45.13.142
polygon: N029.01.29.647,W080.06.55.927 N029.49.23.794,W079.53.56.147 N030.11.59.811,W079.17.02.926 N030.08.31.517,W078.40.54.091 N027.59.40.924,W079.02.47.058 N028.23.30.048,W079.35.17.711 N029.00.17.434,W080.12.57.004
polygon: N028.02.55.117,W083.04.05.136 N027.56.59.645,W082.56.26.513 N027.57.10.844,W082.22.18.857 N027.50.00.000,W082.20.30.986 N027.50.00.000,W083.11.20.311 N028.10.06.173,W083.13.16.898
polygon: N028.10.06.301,W083.13.16.910 N027.50.00.000,W083.11.20.316 N027.50.00.000,W083.30.00.000 N028.23.12.506,W083.30.00.000
polygon: N028.23.43.073,W081.25.37.290 N028.28.56.345,W080.58.18.793 N028.31.08.911,W080.53.47.843 N028.08.05.424,W080.45.23.940 N028.07.07.201,W080.47.40.315 N028.07.07.201,W080.45.02.743 N027.50.00.000,W080.38.49.326 N027.50.00.000,W081.14.43.199 N027.59.50.708,W081.14.43.199
polygon: N028.43.08.191,W080.59.44.336 N028.54.07.491,W080.43.22.197 N029.00.17.337,W080.12.56.904 N028.23.50.658,W079.35.38.803 N027.51.37.368,W079.45.39.082 N027.51.04.003,W079.44.19.097 N027.50.00.000,W079.44.38.733 N027.50.00.000,W080.38.49.326 N028.31.08.911,W080.53.47.843 N028.30.30.679,W080.55.05.988
polygon: N027.51.04.003,W079.44.19.097 N027.51.37.368,W079.45.39.082 N028.23.50.658,W079.35.38.803 N027.59.43.163,W079.02.50.114 N027.50.00.000,W079.05.44.328 N027.50.00.000,W079.44.38.733
polygon: N027.57.17.508,W082.22.20.526 N028.21.00.997,W081.29.40.006 N028.22.43.860,W081.27.20.833 N028.23.32.550,W081.25.32.452 N027.59.50.708,W081.14.43.199 N027.50.00.000,W081.14.43.199 N027.50.00.000,W082.20.30.986
point: N029.11.00.001,W081.30.28.966
label: 57 St. Johns SFC-FL230
label: 134.000
point: N029.22.00.001,W080.42.19.177
label: 58 St. Augustine SFC-FL340
label: 126.350
point: N031.41.12.749,W082.30.00.110
label: ZJX 29 Waycross SFC-FL230
label: 127.575
point: N030.12.30.001,W082.41.57.962
label: ZJX 77 Taylor SFC-FL230
label: 125.375
point: N028.34.47.261,W083.05.44.362
label: ZJX 88 Darbs SFC-FL270
label: 128.050
point: N029.00.53.976,W082.37.32.425
label: ZJX 14 Cedar Key SFC-FL260
label: 135.750
point: N029.18.52.000,W082.08.52.731
label: ZJX 15 Ocala SFC-FL260
label: 133.325
point: N032.24.29.516,W080.37.51.803
label: ZJX 73 Allendale SFC-FL230
label: 132.925
point: N032.50.00.000,W079.20.00.000
label: ZJX 74 Charleston SFC-FL230
label: 134.375
point: N031.09.16.499,W079.05.52.352
label: ZJX 35 Torry SFC-FL360
label: 134.850
point: N031.07.30.000,W080.41.58.332
label: ZJX 53 Brunswick SFC-090 / 54 Jekyll 100-FL230
label: 126.750 / 124.675
point: N028.25.57.278,W078.49.06.572
label: ZMA 18 Adoor SFC-UNL
label: 134.350
point: N029.22.10.804,W079.24.58.064
label: ZMA 17 Bgdog SFC-UNL
label: 128.650
point: N028.00.02.981,W083.06.20.822
label: ZMA 07 Sarasota to FL270
label: 132.350
point: N028.01.46.243,W083.21.15.295
label: ZMA 08 Cigar SFC-UNL
label: 133.900
point: N028.09.29.502,W081.02.50.127
label: ZMA 22 Bairn to FL230
label: 133.475
point: N028.27.41.503,W080.17.22.942
label: ZMA 23 Stoop to FL230
label: 126.950
point: N028.04.37.670,W079.27.52.196
label: ZMA 20 Palm Beach to FL230
label: 132.150
point: N028.05.52.843,W081.35.33.932
label: ZMA 67 Lakeland to FL230
label: 127.200
```

| Sector | Name | Altitudes | Freq | Where |
|---|---|---|---|---|
| 57 | St. Johns | SFC-FL230 | 134.000 | Under Green Cove |
| 53 | Brunswick | SFC-090 | 126.750 | Under States, below Jekyll |
| 54 | Jekyll | 100-FL230 | 124.675 | Under States, south part |
| 73 | Allendale | SFC-FL230 | 132.925 | Under States, north part |
| 74 | Charleston | SFC-FL230 | 134.375 | Northeast of Allendale |
| 15 | Ocala | SFC-FL260 | 133.325 | West of St. Johns |
| 77 | Taylor | SFC-FL230 | 125.375 | Northwest of St. Johns |
| 29 | Waycross | SFC-FL230 | 127.575 | West of Jekyll |

73 Allendale works CHS and SAV arrivals. 54 Jekyll works JAX and SAV arrivals.

## Sector procedures

Each sector's general procedures and descent table, from SOP chapter 8 (8.2-8.6). Only the sectors you are working are shown. BDRY means the boundary with the named sector.

::: if tcp:68
### 68 States (FL240-FL340)

- States / Hunter may turn aircraft from St. Augustine / Green Cove / Keystone to the east (check active warning areas).
- Has control for turns from Aiken / Ridgeway 20 NM north of the common boundary, and from Summer / Georgetown south of CHS.
- Route MCO arrivals via the STAR for the landing direction (SNFLD# / GTOUT#).

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB | - | BDRY AOB FL300, descending to FL260 | |
| JAX | LUNNI# | BENTZ at FL260 | |
| MCO | SNFLD# / GTOUT# | BDRY AOB FL340 | STAR per landing direction |
| ORL / SFB | - | BDRY AOB FL300, descending to FL260 | |
| SAV | - | FL240 (issued by Green Cove) | Hand off to Jekyll |
| CLT | STOCR# | BDRY AOB FL290 | Sector 47 boundary |

::: endif tcp:68

::: if tcp:58
### 58 St. Augustine (SFC-FL340)

- Has control for descent 10 NM north of the States / St. Augustine boundary.
- Deliver SSI, BQK and 09J arrivals to JAX APP before the Jekyll boundary.
- Between St. Augustine / St. Johns / Jekyll / States / Green Cove: northbound ODD, southbound EVEN.
- TRACON tops: F11 releases departures at 16,000 and DAB at 11,000.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB | TTHOR# | Descend via | Released 10 NM from the States BDRY |
| DAB | - | 20 NM north of OMN at 12,000 | DAB APP BDRY |
| MCO | GTOUT# / SNFLD# | Descend via | Released 10 NM from the States BDRY |
| MCO | GRDON / WOPNR.ALYNA# | TIMIE at 12,000, 250 kts | MCO south flow; F11 approval first |
| ORL / SFB | TTHOR# | Descend via | Released 10 NM from the States BDRY |
| PBI (DJT) | KENLL.CPTAN# | JOEYY AOB FL280 | |
| PBI (DJT) | JESTR# | DEBRL AOB FL240 | |
| MLB | MLB# / STOOP# | MLB AOB FL240 | |
| TPA / PIE | DADES# | NICCK at 17,000 | Hand off to F11 |

::: endif tcp:58

::: if tcp:57
### 57 St. Johns (SFC-FL230)

- Works F11 and DAB departures to the north, and JAX arrivals via POGIE# / QUBEN#.
- Deliver SSI, BQK and 09J arrivals to JAX APP before the Jekyll boundary.
- Route northbound aircraft clear of the Ocala sector.
- Between St. Johns / St. Augustine / Brunswick / Ocala: northbound ODD, southbound EVEN.
- TRACON tops: F11 releases departures at 16,000 and DAB at 11,000. DAB southbound departures go DAB to F11 climbing to 11,000; F11 climbs them to 14,000 and ships them to Miami Center. F11 also stops at 14,000 on anything it hands straight to Miami, except FSHUN departures, which go to 16,000 (ZMA-F11 LOA). SFB departures out the WORMS DTA go F11 to Daytona Approach at 11,000 to 57 (F11 SOP 3.6).

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB | - | BDRY at 12,000 | DAB APP BDRY |
| JAX | POGIE# / QUBEN# | BASSS at 13,000, 250 kts | |
| JAX | - | BDRY at 11,000 | JAX APP BDRY |

::: endif tcp:57

::: if tcp:75
### 75 Green Cove (FL240-FL340)

- F11 departures to ATL are capped at FL350, DAB departures at FL330.
- Northbound aircraft from St. Johns / Green Cove stay clear of the Ocala sector.
- Between Green Cove / Alma / States / Lake City: northbound ODD, southbound EVEN.
- TRACON tops: F11 releases departures at 16,000 and DAB at 11,000.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CHS | - | BDRY AOB FL330 | Sector 68 boundary |
| SAV | - | BDRY at FL240 | Hand off to 68 |
| ATL | - | AOB FL330 / FL350 | DAB FL330, F11 FL350 |

::: endif tcp:75

::: if tcp:67
### 67 Hunter (FL350+)

- Points out F11 / MLB complex traffic to States, and keeps arrivals in trail of overflights at or above FL340 and other MCO / MLB arrivals.
- States / Hunter may turn aircraft from St. Augustine / Green Cove / Keystone to the east (check active warning areas).
- Has control for turns from Aiken / Ridgeway 20 NM north of the common boundary, and from Summer / Georgetown south of CHS.
- Between Keystone and Hunter: northbound ODD, southbound EVEN.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| MCO | GTOUT# / SNFLD# | - | STAR per MCO configuration |

::: endif tcp:67

::: if tcp:76
### 76 Keystone (FL350+)

- Mayo / Zephyr deliver aircraft at or climbing to an EVEN altitude. South has control for right turns on them 20 NM from the Central / South boundary.
- Between Keystone and Alma / Moultrie, States / Hunter, and Lake City / Lawtey: northbound ODD, southbound EVEN.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CHS | - | FL350 | Descend on entering, hand off to 75 |
| ATL | - | AOB FL330 / FL350 | DAB FL330, F11 FL350 |

::: endif tcp:76

## LOA coordination

### Miami Center (ZMA): general

- On or east of Q77 / V267: northbound odd, southbound even.
- West of Q77 / V267: northbound even, southbound odd.
- Either side may turn aircraft up to 15 degrees within 15 NM of the boundary.
- Interim altitudes count as coordination.
- Accepting a handoff approves the altitude in the data block, climbing, descending or level.

### Miami Center (ZMA): traffic from ZMA

- Green Cove and Keystone have control for turns up to 20 degrees, 15 NM south of the boundary.
- From the Hobee sector: speed and turns up to 30 degrees, 30 NM south of the boundary. ZJX makes any pointouts.
- JAX-area arrivals not routed over LAL, including POGIE and QUBEN: at or below FL310.
- SGJ arrivals: at or below FL230.
- SAV arrivals into Green Cove or Keystone: at or below FL370.
- Q89 traffic: at or above FL370.

### Miami Center (ZMA): traffic to ZMA

- On or east of Q93 / Q97 south of DEBRL: ZMA has control for speed and turns to the east.
- FPR and VRB arrivals: released for descent 15 NM north of the boundary.
- DJT and FXE jets on the CPTAN STAR: at or below FL360.
- SUA arrivals via TUXXI: at or below FL220.
- Y185 traffic: no direct farther southeast than MANLE.

## Altitude rules

- Inside the South Area and with its ZJX neighbors: northbound ODD, southbound EVEN.
- Mayo / Zephyr hand to Green Cove / Keystone at or climbing to an EVEN altitude.
- ATL: F11 departures capped at FL350, DAB departures at FL330.
- ZMA traffic south of the area (MIA, FLL, PBI, RSW arrivals from the south, east and Gulf) is worked by vice's ZMA sectors.

::: endif KEYW
::: endif tcp:68,tcp:58,tcp:57,tcp:75,tcp:67,tcp:76


::: if tcp:78,tcp:87,tcp:14,tcp:15,tcp:77,tcp:88
::: if KEYW
# ZJX Gulf Area

All six Gulf Area sectors are consolidated on 78 Lake City by default. When more controllers join, the lows (14, 15, 77, 88) and 87 come off 78.

Facility info sourced from the Virtual Jacksonville ARTCC (vZJX En Route SOP v1.4, effective 01/22/2026). Built for historical traffic.

| Sector | Name | Altitudes | Freq |
|---|---|---|---|
| 87 | Lawtey | UH FL350+ | 132.825 |
| 78 | Lake City | HI FL240-FL340 | 133.875 |
| 14 | Cedar Key | LO SFC-FL260 | 135.750 |
| 15 | Ocala | LO SFC-FL260 | 133.325 |
| 88 | Darbs | LO SFC-FL270 | 128.050 |
| 77 | Taylor | LO SFC-FL230 | 125.375 |

78 starts at FL240 and sits directly under 87 (same lateral lines). Cedar Key and Ocala own up to FL260 and Darbs up to FL270, but per the SOP they release climbers at FL240 to the high above (78 Lake City, 16 Mayo or 17 Perry), so climbing departures are flashed up as they approach FL240. South of 78 the high airspace belongs to 16 Mayo and 17 Perry.

## Running this scenario
This file works through thousands of predefined routes which contain AI specific actions along them. Instead of working a single sector all by yourself, you work it with 20+ AI controllers around you so you don't feel alone. Please note the following while running the scenario:
1. This file is not perfect. Aircraft routing can be messed up. If you see a handoff/pointout you dont like, don't take it.
2. All AI controller pointouts are assumed to be accepted. There is no functionality to reject it.
3. If you vector someone off course, vector them towards their route and tell them to proceed on course. Do not clear them direct. They will proceed back to their route without doing any weird turns, so long as you turn them towards their route.
4. Avoid giving shortcuts to aircraft. That will ruin the Ai automation.
5. If this briefing does not make sense, read the actual SOP/LOAs on the vZJX website: https://zjxartcc.org
6. Aircraft may not spawn instantly when you first load in. If you want to rush things, you can fast forward. Please note: if you do not take the handoff, the AI automation actions will still take affect.
7. Act promptly while controlling. The AI will literally do it for you if you do not take the handoff. For each sector you have around a ~1-2 minute buffer to accept it before the AI does something on their own.
8. Reference to point 1: Departure aircraft routes are completely hidden. It only shows the SID out of that airport. This is a vice limitation; it does not mean that they are messed up. They will still fly all the way to their destination: thus point 3 and 4.
9. These ZJX files are developed solely for historical traffic. Overflights are not counted.
10. The AI controllers only know when to climb/descend/handoff/pointout. They do not separate aircraft. You are prone to getting stacks / conflicts handed to you.
11. Automated Information Transfer (AIT) procedures are NOT simulated in vice. The AI controllers will hand the aircraft to you, which you shall handoff to the next sector and switch the comms promptly.
12. Descend via may not work with some arrival aircraft. In that case, use a crossing restriction.
13. Best practices: Handoff ASAP, pointout when necessary, use the ERAM predicted track lines, and read the procedures!!!!!!!!!!!!!!!!!!!!!!!!!!!!

## Ultra-high sectors and neighbors

```videomap Ultra-high sectors FL350 and above
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N031.40.00.000,W084.40.00.000 N027.40.00.000,W080.50.00.000

polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.30.32.546,W081.50.33.366 N029.21.30.413,W081.52.02.287 N029.17.10.972,W082.29.28.910 N029.32.49.544,W082.52.29.892 N030.24.11.946,W083.12.51.700
polygon: N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.00.000,W083.06.31.901 N031.40.00.000,W081.30.01.840
polygon: N031.37.39.991,W084.32.15.041 N031.40.00.000,W084.13.32.182 N031.40.00.000,W083.06.31.910 N030.56.13.575,W082.46.50.384 N030.27.26.461,W083.02.12.847 N030.24.26.856,W083.09.24.331 N030.17.23.151,W084.23.03.198 N030.22.33.995,W084.40.00.000 N031.36.43.024,W084.40.00.000
polygon: N030.17.23.150,W084.23.03.206 N030.24.11.251,W083.12.51.423 N029.33.14.285,W082.54.02.808 N029.33.31.295,W082.52.38.296 N029.31.48.096,W082.52.06.713 N029.10.28.474,W082.54.01.872 N028.56.10.082,W083.31.13.609 N029.02.13.469,W083.54.39.659 N029.42.26.280,W084.19.38.694 N029.50.49.736,W084.24.13.874 N030.01.21.518,W084.31.17.893 N030.10.49.712,W084.40.00.000 N030.22.33.993,W084.40.00.000
polygon: N029.17.10.972,W082.29.28.910 N029.21.30.413,W081.52.02.287 N029.30.34.643,W081.50.33.022 N028.59.25.346,W081.42.36.904 N028.11.05.996,W081.51.43.996 N027.57.00.004,W082.22.59.992 N027.57.00.004,W082.56.26.479 N028.24.00.000,W083.31.00.012 N028.33.13.511,W084.00.17.687 N028.45.21.733,W083.43.59.851 N029.02.13.470,W083.54.39.665 N028.56.10.082,W083.31.13.609 N029.10.28.474,W082.54.01.872 N029.32.31.157,W082.52.02.838
polygon: N030.27.48.891,W081.57.03.563 N030.49.09.239,W081.33.29.857 N030.33.41.420,W081.20.06.676 N030.34.56.035,W080.57.57.398 N030.34.53.734,W080.50.00.000 N028.49.55.060,W080.50.00.000 N028.43.39.993,W080.59.10.020 N028.21.14.398,W081.29.32.061 N028.51.47.542,W081.44.01.444 N028.59.25.423,W081.42.36.923 N029.30.32.973,W081.50.32.596 N030.11.53.470,W082.03.02.283
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N031.40.00.000,W081.30.01.840 N031.40.00.000,W080.50.00.000 N030.34.53.734,W080.50.00.000 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.543,W081.33.30.111
polygon: N029.42.26.096,W084.19.38.615 N028.45.21.731,W083.43.59.854 N028.33.10.584,W084.00.21.834 N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.03.35.445,W084.40.00.000 N029.42.19.666,W084.40.00.000
polygon: N028.09.44.690,W081.54.39.600 N028.21.00.997,W081.29.40.006 N028.44.01.702,W080.58.31.937 N028.20.36.860,W080.50.00.000 N027.40.00.000,W080.50.00.000 N027.40.00.000,W082.04.32.502 N028.01.29.811,W082.13.04.248
polygon: N027.56.59.644,W082.55.18.896 N027.56.59.646,W082.22.59.953 N028.01.29.812,W082.13.04.246 N027.40.00.000,W082.04.32.501 N027.40.00.000,W083.10.23.024 N027.45.12.800,W083.10.52.691
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N027.56.33.889,W082.55.53.380 N027.45.12.802,W083.10.52.694 N027.40.00.000,W083.10.23.026 N027.40.00.000,W084.40.00.000 N028.03.35.084,W084.40.00.000
point: N030.04.04.998,W082.32.33.061
label: 87 Lawtey FL350+
label: 132.825
point: N031.01.34.921,W082.10.43.247
label: ZJX 49 Moultrie FL350+
label: 133.300
point: N031.04.29.998,W084.08.10.666
label: ZJX 32 Ozark FL370-UNL
label: 120.325
point: N029.41.15.000,W083.36.52.660
label: ZJX 85 Micanopy FL350+
label: 128.625
point: N028.40.30.002,W082.48.32.341
label: ZJX 86 Zephyr FL350+
label: 128.425
point: N029.38.40.000,W081.25.01.078
label: ZJX 76 Keystone FL350+
label: 135.450
point: N031.10.34.321,W081.12.00.738
label: ZJX 67 Hunter FL350+
label: 132.425
point: N029.11.10.221,W084.20.42.167
label: ZJX 31 St. George FL370+
label: 134.175
point: N028.08.49.040,W081.18.12.100
label: ZMA 68 Sebring FL360+
label: 133.550
point: N027.48.29.822,W082.35.08.089
label: ZMA 25 Fort Myers FL240+
label: 128.225
point: N028.10.55.291,W083.51.30.723
label: ZMA 08 Cigar SFC-UNL
label: 133.900
```

## High sectors and neighbors

```videomap High sectors
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N031.40.00.000,W084.40.00.000 N027.40.00.000,W080.50.00.000

polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.30.32.546,W081.50.33.366 N029.21.30.413,W081.52.02.287 N029.17.10.972,W082.29.28.910 N029.32.49.544,W082.52.29.892 N030.24.11.946,W083.12.51.700
polygon: N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.00.000,W083.06.31.901 N031.40.00.000,W081.30.01.840
polygon: N030.42.07.074,W083.49.34.630 N031.40.00.000,W084.09.09.903 N031.40.00.000,W083.06.31.901 N030.56.13.575,W082.46.50.384 N030.27.26.453,W083.02.12.851 N030.24.26.852,W083.09.24.340 N030.22.05.187,W083.34.32.464
polygon: N031.37.39.997,W084.32.14.993 N031.40.00.000,W084.13.32.182 N031.40.00.000,W084.09.09.903 N030.42.07.074,W083.49.34.630 N030.22.05.187,W083.34.32.464 N030.17.23.150,W084.23.03.206 N030.22.33.993,W084.40.00.000 N031.36.43.024,W084.40.00.000
polygon: N030.17.23.150,W084.23.03.206 N030.24.11.251,W083.12.51.423 N029.33.14.285,W082.54.02.808 N029.33.31.295,W082.52.38.296 N029.31.48.096,W082.52.06.713 N029.10.28.474,W082.54.01.872 N028.56.10.082,W083.31.13.609 N029.02.13.469,W083.54.39.659 N029.42.26.280,W084.19.38.694 N029.50.49.736,W084.24.13.874 N030.01.21.518,W084.31.17.893 N030.10.49.712,W084.40.00.000 N030.22.33.993,W084.40.00.000
polygon: N029.17.10.972,W082.29.28.910 N029.21.30.413,W081.52.02.287 N029.30.34.643,W081.50.33.022 N028.59.25.346,W081.42.36.904 N028.11.05.996,W081.51.43.996 N027.57.00.004,W082.22.59.992 N027.57.00.004,W082.56.26.479 N028.24.00.000,W083.31.00.012 N028.33.13.511,W084.00.17.687 N028.45.21.733,W083.43.59.851 N029.02.13.470,W083.54.39.665 N028.56.10.082,W083.31.13.609 N029.10.28.474,W082.54.01.872 N029.32.31.157,W082.52.02.838
polygon: N030.27.48.899,W081.57.03.560 N030.49.08.983,W081.33.30.139 N030.33.41.389,W081.20.06.709 N030.17.52.051,W081.19.36.937 N029.21.43.376,W081.16.08.638 N028.43.20.766,W080.59.35.888 N028.21.14.393,W081.29.32.068 N028.51.47.550,W081.44.01.448 N028.59.25.346,W081.42.36.904 N029.30.34.643,W081.50.33.022 N030.11.53.470,W082.03.02.283
polygon: N029.21.43.376,W081.16.08.638 N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.55.115,W080.58.13.774 N030.34.53.734,W080.50.00.000 N028.49.55.060,W080.50.00.000 N028.43.21.989,W080.59.36.416
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N031.40.00.000,W081.30.01.840 N031.40.00.000,W080.50.00.000 N030.34.53.734,W080.50.00.000 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.543,W081.33.30.111
polygon: N029.42.26.096,W084.19.38.615 N028.45.21.731,W083.43.59.854 N028.33.10.584,W084.00.21.834 N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.03.35.445,W084.40.00.000 N029.42.19.666,W084.40.00.000
polygon: N028.20.33.328,W081.30.41.360 N028.44.01.702,W080.58.31.937 N028.20.36.860,W080.50.00.000 N027.40.00.000,W080.50.00.000 N027.40.00.000,W081.11.09.304
polygon: N028.09.44.690,W081.54.39.600 N028.20.33.328,W081.30.41.360 N027.40.00.000,W081.11.09.304 N027.40.00.000,W082.04.32.502 N028.01.29.811,W082.13.04.248
polygon: N027.56.59.644,W082.55.18.896 N027.56.59.646,W082.22.59.953 N028.01.29.812,W082.13.04.246 N027.40.00.000,W082.04.32.501 N027.40.00.000,W083.10.23.024 N027.45.12.800,W083.10.52.691
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N027.56.33.889,W082.55.53.380 N027.45.12.802,W083.10.52.694 N027.40.00.000,W083.10.23.026 N027.40.00.000,W084.40.00.000 N028.03.35.084,W084.40.00.000
point: N030.04.04.998,W082.32.33.061
label: 78 Lake City FL240-FL340
label: 133.875
point: N031.01.34.921,W082.10.43.247
label: ZJX 50 Alma FL240-FL340
label: 135.975
point: N031.18.16.497,W083.29.22.317
label: ZJX 33 Geneva FL240-FL360
label: 125.050
point: N031.05.04.659,W084.18.52.442
label: ZJX 34 Seminole FL240-FL360
label: 128.075
point: N029.41.15.000,W083.36.52.660
label: ZJX 17 Perry FL240-FL340
label: 135.625
point: N028.40.30.002,W082.48.32.341
label: ZJX 16 Mayo FL270-FL340
label: 125.175
point: N029.43.21.500,W081.35.45.793
label: ZJX 75 Green Cove FL240-FL340
label: 127.475
point: N029.50.48.694,W081.03.57.866
label: ZJX 58 St. Augustine SFC-FL340
label: 126.350
point: N031.10.34.321,W081.12.00.738
label: ZJX 68 States FL240-FL340
label: 126.125
point: N029.11.10.221,W084.20.42.167
label: ZJX 30 Nepta SFC-FL360
label: 135.925
point: N028.02.44.286,W081.05.39.468
label: ZMA 65 Boyle FL240-FL350
label: 125.075
point: N028.00.27.558,W081.43.23.326
label: ZMA 64 Avon FL240-FL350
label: 126.525
point: N027.48.29.822,W082.35.08.089
label: ZMA 25 Fort Myers FL240+
label: 128.225
point: N028.10.55.291,W083.51.30.723
label: ZMA 08 Cigar SFC-UNL
label: 133.900
```

## Low sectors

```videomap Low sectors
file: videomaps/ZJX-stars.mappack
map: ZJX LOW TEST
map: State Lines
width: 100%
extent: N031.40.00.000,W084.40.00.000 N027.40.00.000,W080.50.00.000

polygon: N030.36.55.908,W082.37.55.708 N030.47.22.762,W082.37.55.708 N030.35.55.724,W081.54.46.469 N030.28.39.389,W081.59.14.680 N029.56.00.360,W081.58.28.655 N030.03.00.533,W082.17.05.932 N029.47.32.078,W082.40.09.602 N029.48.18.702,W082.53.59.485 N029.47.48.214,W083.05.53.239 N030.23.12.264,W083.33.39.618 N030.36.55.908,W083.35.41.011
polygon: N029.16.14.781,W084.02.10.350 N029.12.28.518,W082.53.01.460 N029.11.58.582,W082.52.59.552 N029.12.06.718,W082.52.36.420 N028.44.28.738,W082.42.53.273 N028.23.34.303,W082.39.39.859 N027.57.00.004,W082.39.25.027 N027.57.00.004,W082.56.29.998 N028.23.57.210,W083.30.44.798 N028.33.02.546,W084.01.07.809 N028.46.19.603,W083.45.37.490 N029.15.59.379,W084.03.47.463
polygon: N029.47.32.078,W082.40.09.602 N029.49.03.697,W082.37.53.064 N029.17.32.867,W082.30.44.248 N028.41.19.532,W082.21.48.611 N028.34.57.811,W081.47.14.733 N028.11.05.996,W081.51.43.996 N027.57.00.738,W082.23.10.457 N027.57.00.004,W082.39.25.027 N028.23.34.303,W082.39.39.859 N028.44.28.738,W082.42.53.273 N029.13.28.841,W082.53.05.305 N029.27.32.508,W082.53.59.071 N029.48.18.679,W082.53.59.071
polygon: N030.03.00.533,W082.17.05.932 N029.55.54.124,W081.58.12.074 N028.59.34.292,W081.42.08.093 N028.51.37.718,W081.43.56.997 N028.51.50.998,W081.44.03.008 N028.34.57.816,W081.47.14.762 N028.41.19.532,W082.21.48.611 N029.17.32.867,W082.30.44.248 N029.49.03.697,W082.37.53.064
polygon: N030.36.39.895,W083.35.38.302 N030.38.44.729,W084.02.10.626 N030.22.26.886,W084.40.00.000 N031.40.00.000,W084.40.00.000 N031.40.00.000,W083.34.15.109
polygon: N030.38.44.729,W084.02.10.626 N030.36.30.305,W083.35.38.652 N030.23.12.264,W083.33.39.618 N029.47.48.214,W083.05.53.239 N029.48.15.905,W082.53.59.071 N029.28.11.820,W082.53.59.071 N029.16.14.802,W084.02.10.748 N029.16.20.792,W084.04.00.577 N029.42.16.793,W084.19.53.506 N029.42.16.405,W084.19.16.313 N029.50.52.962,W084.24.13.874 N030.00.58.968,W084.31.40.224 N030.10.46.908,W084.40.00.000 N030.22.26.886,W084.40.00.000
polygon: N031.40.00.000,W083.34.15.109 N031.40.00.000,W082.00.01.134 N031.23.19.205,W082.00.14.198 N031.00.11.974,W081.46.50.768 N030.48.04.295,W081.42.08.093 N030.35.55.667,W081.54.46.256 N030.47.22.762,W082.37.55.708 N030.36.55.908,W082.37.55.708 N030.36.55.908,W083.35.37.951
polygon: N029.55.29.503,W081.58.00.304 N029.56.59.755,W081.58.30.050 N030.28.39.389,W081.59.14.680 N030.32.01.825,W081.57.10.244 N030.33.30.978,W081.21.40.615 N030.32.54.400,W081.20.24.154 N029.02.10.421,W081.15.13.788 N028.55.52.993,W081.13.29.636 N028.43.24.848,W080.59.30.397 N028.20.44.999,W081.30.00.000 N028.51.58.532,W081.43.52.241 N028.59.34.292,W081.42.08.093
polygon: N029.21.43.376,W081.16.08.638 N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.55.115,W080.58.13.774 N030.34.53.734,W080.50.00.000 N028.49.55.060,W080.50.00.000 N028.43.21.989,W080.59.36.416
polygon: N029.42.26.096,W084.19.38.615 N028.45.21.731,W083.43.59.854 N028.33.10.584,W084.00.21.834 N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.03.35.445,W084.40.00.000 N029.42.19.666,W084.40.00.000
polygon: N030.35.07.055,W080.57.44.867 N030.32.59.911,W081.20.23.332 N030.33.30.978,W081.20.26.239 N030.32.54.400,W081.20.24.154 N030.33.30.978,W081.21.40.615 N030.32.01.825,W081.57.10.244 N030.35.55.724,W081.54.46.469 N030.48.04.295,W081.42.08.093 N031.00.11.974,W081.46.50.768 N031.23.19.205,W082.00.14.198 N031.40.00.000,W082.00.01.134 N031.40.00.000,W080.50.00.000 N030.35.07.055,W080.50.00.000
polygon: N029.28.11.386,W082.54.01.549 N029.12.28.518,W082.53.01.460 N029.15.51.824,W083.55.09.404 N029.17.29.489,W083.55.04.078
polygon: N028.02.55.117,W083.04.05.136 N027.56.59.645,W082.56.26.513 N027.57.10.844,W082.22.18.857 N027.40.00.000,W082.18.00.762 N027.40.00.000,W083.10.23.024 N028.10.06.173,W083.13.16.898
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N028.10.06.301,W083.13.16.910 N027.40.00.000,W083.10.23.026 N027.40.00.000,W084.40.00.000 N028.03.35.084,W084.40.00.000
polygon: N028.23.43.073,W081.25.37.290 N028.28.56.345,W080.58.18.793 N028.31.08.911,W080.53.47.843 N028.20.43.359,W080.50.00.000 N027.40.00.000,W080.50.00.000 N027.40.00.000,W081.11.10.566 N027.44.16.800,W081.12.31.662 N027.44.16.800,W081.14.43.199 N027.59.50.708,W081.14.43.199
polygon: N027.57.17.508,W082.22.20.526 N028.21.00.997,W081.29.40.006 N028.22.43.860,W081.27.20.833 N028.23.32.550,W081.25.32.452 N027.59.50.708,W081.14.43.199 N027.44.16.800,W081.14.43.199 N027.44.16.800,W081.12.31.662 N027.40.00.000,W081.11.10.566 N027.40.00.000,W082.18.00.762
point: N030.12.30.001,W082.41.57.962
label: 77 Taylor SFC-FL230
label: 125.375
point: N028.38.45.001,W083.17.33.474
label: 88 Darbs SFC-FL270
label: 128.050
point: N028.58.22.499,W082.36.59.527
label: 14 Cedar Key SFC-FL260
label: 135.750
point: N029.18.52.000,W082.08.52.731
label: 15 Ocala SFC-FL260
label: 133.325
point: N031.09.22.326,W084.07.27.722
label: ZJX 12 Albany SFC-FL230
label: 125.750
point: N030.00.12.160,W083.53.27.591
label: ZJX 28 Tallahassee SFC-FL230
label: 127.800
point: N031.08.23.544,W082.43.49.606
label: ZJX 29 Waycross SFC-FL230
label: 127.575
point: N029.11.00.001,W081.30.28.966
label: ZJX 57 St. Johns SFC-FL230
label: 134.000
point: N029.50.48.694,W081.03.57.866
label: ZJX 58 St. Augustine SFC-FL340
label: 126.350
point: N029.11.10.221,W084.20.42.167
label: ZJX 30 Nepta SFC-FL360
label: 135.925
point: N031.14.30.567,W081.22.00.405
label: ZJX 53 Brunswick SFC-090 / 54 Jekyll 100-FL230
label: 126.750 / 124.675
point: N029.22.50.437,W083.09.06.954
label: ZJX 28 SFC-100 / 88 101-FL270
point: N027.50.44.507,W083.02.05.416
label: ZMA 07 Sarasota to FL270
label: 132.350
point: N028.05.20.805,W083.52.06.736
label: ZMA 08 Cigar SFC-UNL
label: 133.900
point: N028.10.36.116,W081.04.27.507
label: ZMA 22 Bairn to FL230
label: 133.475
point: N028.05.52.843,W081.35.33.932
label: ZMA 67 Lakeland to FL230
label: 127.200
```

## Sector procedures

Each sector's general procedures and descent table, from SOP chapter 6 (6.1-6.6). Only the sectors you are working are shown. BDRY means the boundary with the named sector.

::: if tcp:78
### 78 Lake City (FL240-FL340)

- Sequences arrivals into the F11 and TPA TRACONs.
- Between Green Cove / Keystone, Alma / Moultrie and Lake City / Lawtey: northbound ODD, southbound EVEN.
- Between the Central and Gulf Area sectors: northbound EVEN, southbound ODD.
- Has control for turns and climbs from Cedar Key.
- Altimeters: add KJAX KGNV KTPA KMCO KTLH KVLD with AR (e.g. AR KJAX); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| MCO | JAFAR# | BDRY AOB FL250 | Sector 15 boundary |
| MCO | GRNCH# | ELITE at FL260 | In-trail spacing to F11 |
| MCO | LEESE# | AOB FL270 | Sector 15 boundary |
| MCO | SHREK# | AOB FL240 descending to FL190 | Sector 77 / 15 boundary, turboprops |
| SFB | SHREK# / OCF.V159 | BDRY descending | Sector 15 boundary |
| ATL | advertised STAR | BDRY AOB FL370 | |
| PGD | LUBBR# | Abeam BATTN AOB FL270 | Released for turns and descents |
| SRQ | LUBBR# / GNV..VARZE..BREKR | Abeam SSPAZ / GNV at FL270 | Released for turns and descents |
| TPA complex | DADES# / LZARD# | Over or abeam CAPOH at FL270 | |

::: endif tcp:78

::: if tcp:87
### 87 Lawtey (FL350+)

- Works traffic along the west coast of Florida and Florida departures to the west.
- Between Green Cove / Keystone, Alma / Moultrie and Lake City / Lawtey: northbound ODD, southbound EVEN.
- Between the Central and Gulf Area sectors: northbound EVEN, southbound ODD.
- Altimeters: add KJAX KTPA KMCO KTLH KSAV KGNV with AR (e.g. AR KJAX); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| PGD | LUBBR# | FL350 | Descend on entering, hand off to 78 |

::: endif tcp:87

::: if tcp:14
### 14 Cedar Key (SFC-FL260)

- Works F11 and TPA departures, including where they climb through Darbs airspace.
- Lake City has control for turns and climbs from Cedar Key.
- CAMAN DTA departures filed via OSPRY / GDUNN are not cleared past GDUNN.
- Deliver CAMAN South DTA traffic to Mayo on course (or on a heading) inside the climb corridor; show headings in the fourth line.
- Between Taylor / Cedar Key / Ocala: northbound EVEN, southbound ODD.
- Altimeters: add KTPA KPIE KBKV KGNV KOCF with AR (e.g. AR KTPA); vice does not preset the ALTIM SET list.
- TRACON tops: TPA releases departures at 12,000, F11 at 16,000, JAX at 15,000, GNV at 10,000, DAB at 11,000. You're flashed TRACON departures before they reach the top.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| F11 | BITTE.JAFAR# | Descend via | Assigned direction of arrival |
| F11 | BITTE.SHREK# | WANDD at 11,000 | Hand off to JAX Vitts |

::: endif tcp:14

::: if tcp:15
### 15 Ocala (SFC-FL260)

- Sequences arrivals into the F11, JAX and TPA TRACONs.
- Has control for descent on contact from Cedar Key for GNV arrivals.
- Between Taylor / Cedar Key / Ocala: northbound EVEN, southbound ODD.
- Between Ocala and St. Johns: northbound ODD, southbound EVEN.
- Altimeters: add KGNV KOCF KLEE KMCO KSFB KJAX with AR (e.g. AR KGNV); vice does not preset the ALTIM SET list.
- TRACON tops: TPA releases departures at 12,000, F11 at 16,000, JAX at 15,000, GNV at 10,000, DAB at 11,000. You're flashed TRACON departures before they reach the top.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| F11 | GRNCH# / JAFAR# | Descend via | |
| F11 | LEESE# | SHIMM at 11,000 | South ops, 250 kts |
| F11 | BIGDE / BITTE.SHREK# | WANDD at 11,000 | Transfer to JAX APP |
| F11 | MMOSS.SHREK# | GRTNT at 11,000 | Transfer to JAX APP |
| JAX | TEBOW# | MCFIE at 12,000 | |
| JAX | - | BDRY at 11,000 | JAX APP BDRY |
| SRQ | LUBBR# | LUBBR at 13,000 (props 11,000) | |
| SRQ | VARZE..BREKR | TPA BDRY AOB 13,000 (props 11,000) | |
| TPA / PIE | DADES# | OLENE at 13,000 | Props: PIE 9,000, TPA 11,000 |
| TPA / PIE | DADES direct | BDRY at 13,000 | Props: PIE 9,000, TPA 11,000 |
| PGD | BREKR LUBBR# | BREKR AOB FL210 | |

::: endif tcp:15

::: if tcp:77
### 77 Taylor (SFC-FL230)

- Works JAX TRACON arrivals and covers Lake City (LCQ).
- Between Taylor and Waycross / Baxley / Tallahassee / Cedar Key / Ocala: northbound EVEN, southbound ODD.
- Altimeters: add KLCQ KGNV KJAX KVLD KTLH with AR (e.g. AR KLCQ); vice does not preset the ALTIM SET list.
- TRACON tops: TPA releases departures at 12,000, F11 at 16,000, JAX at 15,000, GNV at 10,000, DAB at 11,000. You're flashed TRACON departures before they reach the top.
- Lake City (KLCQ) and Suwannee County (24J, Live Oak) are your airports. Departures are call for release: release them from the Releases list in Launch Control. They call off the ground at or below 3,000; climb them and hand them to JAX (J1W), GNV (J1G), Valdosta/Tallahassee (L1E), 28 or 29. Arrivals come from 29 and 28 at 11,000, from GNV at 8,000 and from JAX at 6,000. Clear them for the RNAV approach (KLCQ RNAV 10/28, 24J RNAV 7/25). If 77 is run by the computer, it releases them itself.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| JAX | MARQO# | COROE at 11,000 | |
| TLH | - | BDRY at 11,000 | TLH APP BDRY |
| VLD | - | BDRY at 11,000 | VAD APP BDRY |

::: endif tcp:77

::: if tcp:88
### 88 Darbs (SFC-FL270)

- Works the NW arrivals into the TPA TRACON. Departures climbing through your airspace belong to Cedar Key, not you.
- Aircraft at FL240 filed higher are released for climb from Darbs to Perry inside the climb corridor.
- Altimeters: add KTPA KPIE KSRQ KBKV KLAL with AR (e.g. AR KTPA); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| JAX Vitts arrivals | - | BDRY at 11,000 | JAX TRACON BDRY |
| PIE | BANGZ# / direct BANGZ | BANGZ at 10,000 | Props: CORRL at 9,000 |
| SRQ | BANGZ# / direct BANGZ | BANGZ at 13,000 | Props: 11,000 |
| TPA | MAATY# | MAATY at 11,000 | Props: AOB 9,000 |
| PGD | PIKKR# | WHITL AOB FL230 | |

::: endif tcp:88

## Altitude rules

- Inside the Gulf Area (Taylor / Cedar Key / Ocala) and between Central and Gulf: northbound EVEN, southbound ODD.
- With the East and South Areas (Alma / Moultrie, Green Cove / Keystone): northbound ODD, southbound EVEN.
- Ocala and St. Johns: northbound ODD, southbound EVEN.

::: endif KEYW
::: endif tcp:78,tcp:87,tcp:14,tcp:15,tcp:77,tcp:88

::: if tcp:10,tcp:12,tcp:28,tcp:29,tcp:11,tcp:30,tcp:21,tcp:31
::: if KDTS
# ZJX West Area

All eight West Area sectors are consolidated on 30 Nepta by default: 30 takes 31 and 11, and 11 takes 21 and the lows (10, 12, 28, 29). When more controllers join, sectors come off in that order.

Facility info sourced from the Virtual Jacksonville ARTCC (vZJX En Route SOP v1.4, effective 01/22/2026; Pensacola TRACON SOP 5.15). Built for historical traffic.

| Sector | Name | Altitudes | Freq |
|---|---|---|---|
| 21 | Enterprise | UH FL350+ | 135.125 |
| 31 | St. George | UH FL370+ | 134.175 |
| 11 | Brewton | HI FL240-FL340 | 124.475 |
| 30 | Nepta | SFC-FL360 (gulf) | 135.925 |
| 10 | Crestview | LO SFC-FL230 | 120.200 |
| 12 | Albany | LO SFC-FL230 | 125.750 |
| 28 | Tallahassee | LO SFC-FL230 | 127.800 |
| 29 | Waycross | LO SFC-FL230 | 127.575 |

21 sits over 11, 31 over 30. 30 owns the gulf from the surface up to FL360.

## Running this scenario
This file works through thousands of predefined routes which contain AI specific actions along them. Instead of working a single sector all by yourself, you work it with 20+ AI controllers around you so you don't feel alone. Please note the following while running the scenario:
1. This file is not perfect. Aircraft routing can be messed up. If you see a handoff/pointout you dont like, don't take it.
2. All AI controller pointouts are assumed to be accepted. There is no functionality to reject it.
3. If you vector someone off course, vector them towards their route and tell them to proceed on course. Do not clear them direct. They will proceed back to their route without doing any weird turns, so long as you turn them towards their route.
4. Avoid giving shortcuts to aircraft. That will ruin the Ai automation.
5. If this briefing does not make sense, read the actual SOP/LOAs on the vZJX website: https://zjxartcc.org
6. Aircraft may not spawn instantly when you first load in. If you want to rush things, you can fast forward. Please note: if you do not take the handoff, the AI automation actions will still take affect.
7. Act promptly while controlling. The AI will literally do it for you if you do not take the handoff. For each sector you have around a ~1-2 minute buffer to accept it before the AI does something on their own.
8. Reference to point 1: Departure aircraft routes are completely hidden. It only shows the SID out of that airport. This is a vice limitation; it does not mean that they are messed up. They will still fly all the way to their destination: thus point 3 and 4.
9. These ZJX files are developed solely for historical traffic. Overflights are not counted.
10. The AI controllers only know when to climb/descend/handoff/pointout. They do not separate aircraft. You are prone to getting stacks / conflicts handed to you.
11. Automated Information Transfer (AIT) procedures are NOT simulated in vice. The AI controllers will hand the aircraft to you, which you shall handoff to the next sector and switch the comms promptly.
12. Descend via may not work with some arrival aircraft. In that case, use a crossing restriction.
13. Best practices: Handoff ASAP, pointout when necessary, use the ERAM predicted track lines, and read the procedures!!!!!!!!!!!!!!!!!!!!!!!!!!!!

## Ultra-high sectors and neighbors

Labels show sector, strata (SOP v1.4 ch.3) and frequency. 21 sits laterally over 11 and 31 over 30. ZHU 72 Ocean East starts at 11,000 west of about 88W, where ZHU 30 Offshore East has SFC-100, and at the surface east of it. Miami and Houston sectors are from their own sector maps.

```videomap Ultra-high sectors FL350 and above
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N033.00.00.000,W089.30.00.000 N026.40.00.000,W081.40.00.000

polygon: N030.50.44.999,W087.41.00.002 N030.57.22.196,W087.39.31.732 N031.16.51.205,W087.23.57.441 N031.29.30.001,W086.56.59.989 N031.42.11.411,W085.52.57.822 N030.42.55.051,W085.09.29.174 N030.01.21.518,W084.31.17.893 N029.50.49.736,W084.24.13.874 N029.42.26.096,W084.19.38.615 N029.42.19.634,W084.40.06.089 N029.41.08.552,W084.40.43.277 N029.38.52.811,W084.43.34.388 N029.32.57.044,W084.55.50.858 N029.32.11.738,W085.01.55.384 N029.32.31.157,W085.04.53.911 N029.36.49.946,W085.13.19.776 N029.36.30.542,W085.22.07.972 N029.38.07.544,W085.25.06.499 N029.55.46.423,W085.41.21.041 N029.58.01.787,W085.55.43.964 N029.58.01.787,W088.01.30.007 N030.13.22.181,W088.01.23.578 N030.30.59.998,W087.54.59.990 N030.38.01.494,W087.54.56.750 N030.40.59.110,W087.48.30.827 N030.41.29.494,W087.42.59.782
polygon: N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.02.39.844,W084.56.35.491 N027.29.45.146,W085.15.26.258 N027.00.12.715,W086.00.04.338 N027.30.00.000,W087.41.00.002 N028.08.29.998,W088.00.00.000 N029.34.30.004,W088.00.49.986 N029.58.00.001,W088.01.30.007 N029.58.01.787,W085.55.43.964 N029.55.46.423,W085.41.21.041 N029.38.07.544,W085.25.06.499 N029.36.30.542,W085.22.07.972 N029.36.49.946,W085.13.19.776 N029.32.31.157,W085.04.53.911 N029.32.11.738,W085.01.55.384 N029.32.57.044,W084.55.50.858 N029.38.52.811,W084.43.34.388 N029.41.08.552,W084.40.43.277 N029.42.19.634,W084.40.06.089 N029.42.26.280,W084.19.38.694 N028.45.21.733,W083.43.59.851 N028.33.10.584,W084.00.21.834
polygon: N031.40.31.054,W084.09.20.412 N031.40.52.525,W084.06.26.334 N031.40.52.525,W083.06.55.530 N030.56.13.552,W082.46.50.374 N030.27.26.453,W083.02.12.851 N030.24.26.852,W083.09.24.340 N030.17.23.150,W084.23.03.206 N030.26.51.046,W084.54.43.360 N030.42.55.051,W085.09.29.174 N031.42.11.411,W085.52.57.822 N031.45.45.004,W085.35.00.010 N031.31.59.999,W085.18.30.002
polygon: N029.33.14.285,W082.54.02.808 N029.33.31.295,W082.52.38.296 N029.31.48.096,W082.52.06.713 N029.10.28.474,W082.54.01.872 N028.56.10.082,W083.31.13.609 N029.02.13.470,W083.54.39.665 N029.42.26.271,W084.19.38.710 N029.50.49.736,W084.24.13.874 N030.01.21.518,W084.31.17.893 N030.26.51.046,W084.54.43.360 N030.17.23.150,W084.23.03.206 N030.24.11.251,W083.12.51.423 N029.40.26.537,W082.54.01.872 N029.37.27.073,W082.54.02.808 N029.37.34.241,W082.53.27.194 N029.35.41.890,W082.53.04.581 N029.35.31.243,W082.53.57.480
polygon: N028.09.45.000,W081.54.42.991 N027.57.00.004,W082.22.59.992 N027.57.00.004,W082.56.26.479 N028.24.00.000,W083.31.00.012 N028.33.13.511,W084.00.17.687 N028.45.21.733,W083.43.59.851 N029.02.13.470,W083.54.39.665 N028.56.10.082,W083.31.13.609 N029.10.28.474,W082.54.01.872 N029.32.31.157,W082.52.02.838 N029.17.10.972,W082.29.28.910 N029.21.30.413,W081.52.02.287 N029.30.34.643,W081.50.33.022 N028.59.25.346,W081.42.36.904 N028.11.05.996,W081.51.43.996
polygon: N030.09.15.998,W088.01.30.007 N030.12.00.004,W088.09.49.993 N030.08.55.000,W088.25.30.011 N030.10.09.995,W088.31.30.007 N030.11.01.000,W088.41.39.995 N030.00.00.000,W089.01.59.999 N030.00.00.000,W089.18.18.000 N029.55.19.999,W089.29.59.010 N030.03.45.115,W089.36.00.000 N030.28.02.267,W089.36.00.000 N031.11.07.001,W089.15.43.999 N031.32.59.996,W089.00.29.992 N031.30.59.998,W088.19.29.989 N031.31.14.995,W087.48.59.998 N031.21.30.002,W087.33.00.011 N031.16.50.002,W087.24.00.007 N030.57.29.995,W087.39.29.999 N030.41.30.005,W087.43.00.001 N030.40.59.995,W087.48.30.002 N030.38.10.327,W087.54.56.750 N030.31.11.404,W087.54.59.990 N030.13.14.999,W088.01.30.007
polygon: N029.55.19.999,W089.29.59.010 N030.00.00.000,W089.18.18.000 N030.00.00.000,W089.01.59.999 N030.11.01.000,W088.41.39.995 N030.10.09.995,W088.31.30.007 N030.08.55.000,W088.25.30.011 N030.12.00.004,W088.09.49.993 N030.09.15.998,W088.01.30.007 N029.58.11.456,W088.01.30.007 N029.58.11.456,W088.01.49.616 N029.04.28.024,W088.00.41.283 N028.08.30.598,W088.00.05.293 N028.12.29.995,W088.35.00.010 N028.14.53.999,W088.50.00.010 N028.15.59.998,W089.00.00.000 N028.15.59.998,W089.36.00.000 N029.53.21.740,W089.36.00.000
polygon: N031.37.39.997,W084.32.14.993 N031.31.59.999,W085.18.30.002 N031.45.45.004,W085.35.00.010 N031.29.30.001,W086.56.59.989 N031.16.50.002,W087.24.00.007 N031.31.15.002,W087.48.59.998 N031.30.59.998,W088.19.29.989 N032.19.49.998,W088.20.49.996 N032.37.39.997,W087.56.44.992 N033.00.00.000,W086.34.15.487 N033.00.00.000,W084.42.56.107
polygon: N031.54.50.000,W082.44.30.008 N031.40.59.995,W083.06.45.011 N031.40.59.995,W084.05.59.993 N031.37.39.997,W084.32.14.993 N033.00.00.000,W084.42.56.107 N033.00.00.000,W083.47.08.428 N032.44.00.002,W083.33.40.000
polygon: N028.09.44.690,W081.54.39.600 N028.16.21.384,W081.40.00.000 N026.51.44.084,W081.40.00.000 N026.58.33.971,W081.48.06.145 N028.01.29.811,W082.13.04.248
polygon: N027.56.59.460,W082.55.19.139 N027.56.59.646,W082.22.59.953 N028.01.29.812,W082.13.04.246 N026.58.34.140,W081.48.06.214 N026.51.44.126,W081.40.00.000 N026.40.00.000,W081.40.00.000 N026.40.00.000,W083.03.20.363 N027.27.14.908,W083.07.43.784 N027.27.18.979,W083.09.10.847 N027.45.12.800,W083.10.52.691
polygon: N027.30.00.000,W085.14.58.628 N027.39.16.196,W085.09.44.773 N027.30.45.479,W084.22.43.172 N027.27.14.908,W083.07.43.784 N026.40.00.000,W083.03.21.003 N026.40.00.000,W085.31.46.374 N026.59.34.129,W086.00.38.827
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N027.56.33.889,W082.55.53.380 N027.45.12.802,W083.10.52.694 N027.27.18.979,W083.09.10.847 N027.30.45.479,W084.22.43.172 N027.39.16.196,W085.09.44.773 N028.02.34.001,W084.56.36.010
polygon: N027.49.48.000,W087.51.00.000 N027.29.59.683,W087.41.00.174 N027.00.00.000,W086.00.00.000 N026.40.00.000,W085.30.30.000 N026.40.00.000,W089.30.00.000 N028.15.42.001,W089.30.00.000 N028.15.42.001,W089.00.01.120 N028.08.11.077,W087.59.53.747
polygon: N030.56.12.030,W082.46.32.438 N031.40.42.492,W083.06.31.279 N032.09.26.852,W082.20.07.260 N032.33.45.000,W081.56.00.002 N032.40.50.776,W081.53.50.147 N032.32.26.625,W081.40.00.000 N030.43.16.018,W081.40.00.000 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294
polygon: N029.40.26.443,W082.53.43.872 N030.23.51.603,W083.12.23.371 N030.24.09.629,W083.09.19.110 N030.27.15.044,W083.01.58.929 N030.55.56.877,W082.46.38.874 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.30.57.563,W081.50.40.917 N029.21.46.735,W081.52.17.850 N029.17.29.621,W082.29.24.327 N029.32.55.617,W082.52.08.423 N029.35.06.806,W082.53.16.410 N029.35.43.695,W082.52.46.672 N029.37.41.167,W082.53.10.580 N029.38.02.303,W082.53.44.624
polygon: N032.44.12.185,W083.33.26.728 N033.00.00.000,W083.46.44.896 N033.00.00.000,W081.50.39.504 N032.53.29.998,W081.50.37.007 N032.33.45.000,W081.56.00.002 N032.26.00.002,W082.03.59.998 N032.17.30.005,W082.11.59.989 N032.10.00.005,W082.20.00.010 N031.54.59.734,W082.44.14.286
point: N030.34.40.965,W086.28.25.957
label: 21 Enterprise FL350+
label: 135.125
point: N028.25.05.801,W086.05.26.675
label: 31 St. George FL370+
label: 134.175
point: N031.14.06.785,W084.13.37.648
label: ZJX 32 Ozark FL370-UNL
label: 120.325
point: N029.41.04.408,W083.36.32.999
label: ZJX 85 Micanopy FL350+
label: 128.625
point: N028.40.22.366,W082.48.27.630
label: ZJX 86 Zephyr FL350+
label: 128.425
point: N030.44.30.005,W088.35.15.524
label: ZHU 37 Hattiesburg FL350+
label: 126.875
point: N029.19.28.701,W088.48.30.188
label: ZHU 92 Voodo FL350+
label: 132.600
point: N032.04.36.888,W086.28.06.679
label: ZTL 08 Martin Lake FL350+
label: 125.875
point: N032.17.31.993,W083.53.46.369
label: ZTL 27 Hampton FL350+
label: 125.825
point: N027.36.46.781,W081.51.21.540
label: ZMA 68 Sebring FL360+
label: 133.550
point: N027.11.54.849,W082.30.06.547
label: ZMA 25 Fort Myers FL240+
label: 128.225
point: N027.09.56.016,W084.22.43.893
label: ZMA 89 Frosty SFC-UNL
label: 124.825
point: N028.01.26.848,W083.51.16.513
label: ZMA 08 Cigar SFC-UNL
label: 133.900
point: N027.36.39.175,W088.37.36.870
label: ZHU 72 Ocean East
label: 135.775
point: N031.18.47.995,W082.17.59.816
label: ZJX 49 Moultrie FL350+
label: 133.300
point: N030.00.08.482,W082.30.41.173
label: ZJX 87 Lawtey FL350+
label: 132.825
point: N032.26.46.001,W082.39.29.776
label: ZTL 23 Clark Hill FL350+
label: 124.325
```

## High sectors and neighbors

```videomap High sectors
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N033.00.00.000,W089.30.00.000 N026.40.00.000,W081.40.00.000

polygon: N030.50.44.999,W087.41.00.002 N030.57.22.196,W087.39.31.732 N031.16.51.205,W087.23.57.441 N031.29.30.001,W086.56.59.989 N031.42.11.411,W085.52.57.822 N030.42.55.051,W085.09.29.174 N030.01.21.518,W084.31.17.893 N029.50.49.736,W084.24.13.874 N029.42.26.096,W084.19.38.615 N029.42.19.634,W084.40.06.089 N029.41.08.552,W084.40.43.277 N029.38.52.811,W084.43.34.388 N029.32.57.044,W084.55.50.858 N029.32.11.738,W085.01.55.384 N029.32.31.157,W085.04.53.911 N029.36.49.946,W085.13.19.776 N029.36.30.542,W085.22.07.972 N029.38.07.544,W085.25.06.499 N029.55.46.423,W085.41.21.041 N029.58.01.787,W085.55.43.964 N029.58.01.787,W088.01.30.007 N030.13.22.181,W088.01.23.578 N030.30.59.998,W087.54.59.990 N030.38.01.494,W087.54.56.750 N030.40.59.110,W087.48.30.827 N030.41.29.494,W087.42.59.782
polygon: N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.02.39.844,W084.56.35.491 N027.29.45.146,W085.15.26.258 N027.00.12.715,W086.00.04.338 N027.30.00.000,W087.41.00.002 N028.08.29.998,W088.00.00.000 N029.34.30.004,W088.00.49.986 N029.58.00.001,W088.01.30.007 N029.58.01.787,W085.55.43.964 N029.55.46.423,W085.41.21.041 N029.38.07.544,W085.25.06.499 N029.36.30.542,W085.22.07.972 N029.36.49.946,W085.13.19.776 N029.32.31.157,W085.04.53.911 N029.32.11.738,W085.01.55.384 N029.32.57.044,W084.55.50.858 N029.38.52.811,W084.43.34.388 N029.41.08.552,W084.40.43.277 N029.42.19.634,W084.40.06.089 N029.42.26.280,W084.19.38.694 N028.45.21.733,W083.43.59.851 N028.33.10.584,W084.00.21.834
polygon: N031.38.32.755,W084.25.19.518 N031.40.31.054,W084.09.20.412 N030.42.07.074,W083.49.34.630 N030.22.05.187,W083.34.32.464 N030.17.23.150,W084.23.03.206 N030.26.51.046,W084.54.43.360 N030.42.55.051,W085.09.29.174 N031.42.11.411,W085.52.57.822 N031.45.45.004,W085.35.00.010 N031.31.59.999,W085.18.30.002
polygon: N029.33.14.285,W082.54.02.808 N029.33.31.295,W082.52.38.296 N029.31.48.096,W082.52.06.713 N029.10.28.474,W082.54.01.872 N028.56.10.082,W083.31.13.609 N029.02.13.470,W083.54.39.665 N029.42.26.271,W084.19.38.710 N029.50.49.736,W084.24.13.874 N030.01.21.518,W084.31.17.893 N030.26.51.046,W084.54.43.360 N030.17.23.150,W084.23.03.206 N030.24.11.251,W083.12.51.423 N029.40.26.537,W082.54.01.872 N029.37.27.073,W082.54.02.808 N029.37.34.241,W082.53.27.194 N029.35.41.890,W082.53.04.581 N029.35.31.243,W082.53.57.480
polygon: N028.09.45.000,W081.54.42.991 N027.57.00.004,W082.22.59.992 N027.57.00.004,W082.56.26.479 N028.24.00.000,W083.31.00.012 N028.33.13.511,W084.00.17.687 N028.45.21.733,W083.43.59.851 N029.02.13.470,W083.54.39.665 N028.56.10.082,W083.31.13.609 N029.10.28.474,W082.54.01.872 N029.32.31.157,W082.52.02.838 N029.17.10.972,W082.29.28.910 N029.21.30.413,W081.52.02.287 N029.30.34.643,W081.50.33.022 N028.59.25.346,W081.42.36.904 N028.11.05.996,W081.51.43.996
polygon: N031.46.03.706,W085.35.21.993 N031.25.02.780,W087.17.59.406 N031.16.50.002,W087.24.00.007 N031.31.15.002,W087.48.59.998 N031.30.59.998,W088.19.29.989 N032.19.49.998,W088.20.49.996 N032.37.39.997,W087.56.44.992 N033.01.19.996,W086.29.20.011 N032.14.14.996,W086.08.30.012
polygon: N030.09.15.998,W088.01.30.007 N030.12.00.004,W088.09.49.993 N030.08.55.000,W088.25.30.011 N030.10.09.995,W088.31.30.007 N030.11.01.000,W088.41.39.995 N030.00.00.000,W089.01.59.999 N030.00.00.000,W089.18.18.000 N029.55.19.999,W089.29.59.010 N030.03.45.115,W089.36.00.000 N030.28.02.267,W089.36.00.000 N031.11.07.001,W089.15.43.999 N031.32.59.996,W089.00.29.992 N031.30.59.998,W088.19.29.989 N031.31.14.995,W087.48.59.998 N031.21.30.002,W087.33.00.011 N031.16.50.002,W087.24.00.007 N030.57.29.995,W087.39.29.999 N030.41.30.005,W087.43.00.001 N030.40.59.995,W087.48.30.002 N030.38.10.327,W087.54.56.750 N030.31.11.404,W087.54.59.990 N030.13.14.999,W088.01.30.007
polygon: N029.55.19.999,W089.29.59.010 N030.00.00.000,W089.18.18.000 N030.00.00.000,W089.01.59.999 N030.11.01.000,W088.41.39.995 N030.10.09.995,W088.31.30.007 N030.08.55.000,W088.25.30.011 N030.12.00.004,W088.09.49.993 N030.09.15.998,W088.01.30.007 N029.58.11.456,W088.01.30.007 N029.58.11.456,W088.01.49.616 N029.04.28.024,W088.00.41.283 N028.08.30.598,W088.00.05.293 N028.12.29.995,W088.35.00.010 N028.14.53.999,W088.50.00.010 N028.15.59.998,W089.00.00.000 N028.15.59.998,W089.36.00.000 N029.53.21.740,W089.36.00.000
polygon: N028.09.44.690,W081.54.39.600 N028.16.21.385,W081.40.00.000 N026.51.44.084,W081.40.00.000 N026.58.33.971,W081.48.06.145 N028.01.29.811,W082.13.04.248
polygon: N027.56.59.460,W082.55.19.139 N027.56.59.646,W082.22.59.953 N028.01.29.812,W082.13.04.246 N026.58.34.140,W081.48.06.214 N026.51.44.126,W081.40.00.000 N026.40.00.000,W081.40.00.000 N026.40.00.000,W083.03.20.363 N027.27.14.908,W083.07.43.784 N027.27.18.979,W083.09.10.847 N027.45.12.800,W083.10.52.691
polygon: N027.30.00.000,W085.14.58.628 N027.39.16.196,W085.09.44.773 N027.30.45.479,W084.22.43.172 N027.27.14.908,W083.07.43.784 N026.40.00.000,W083.03.21.003 N026.40.00.000,W085.31.46.374 N026.59.34.129,W086.00.38.827
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N027.56.33.889,W082.55.53.380 N027.45.12.802,W083.10.52.694 N027.27.18.979,W083.09.10.847 N027.30.45.479,W084.22.43.172 N027.39.16.196,W085.09.44.773 N028.02.34.001,W084.56.36.010
polygon: N027.49.48.000,W087.51.00.000 N027.29.59.683,W087.41.00.174 N027.00.00.000,W086.00.00.000 N026.40.00.000,W085.30.30.000 N026.40.00.000,W089.30.00.000 N028.15.42.001,W089.30.00.000 N028.15.42.001,W089.00.01.120 N028.08.11.077,W087.59.53.747
polygon: N032.09.47.133,W082.19.47.076 N032.33.45.000,W081.56.00.002 N032.40.50.776,W081.53.50.147 N032.32.26.625,W081.40.00.000 N030.43.16.018,W081.40.00.000 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.32.931,W083.06.46.716
polygon: N031.40.52.525,W083.06.55.530 N030.56.13.575,W082.46.50.384 N030.27.26.453,W083.02.12.851 N030.24.26.852,W083.09.24.340 N030.24.13.710,W083.12.27.159 N030.24.29.167,W083.12.53.159 N030.22.24.078,W083.34.24.137 N030.42.15.574,W083.49.18.504 N031.40.33.304,W084.09.02.171 N031.40.52.525,W084.06.26.334
polygon: N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.30.57.563,W081.50.40.917 N029.21.46.735,W081.52.17.850 N029.17.29.621,W082.29.24.327 N029.32.55.617,W082.52.08.423 N029.33.55.748,W082.52.48.054 N029.35.06.806,W082.53.16.410 N029.35.41.931,W082.52.46.581 N029.37.37.793,W082.53.09.548 N029.38.02.303,W082.53.44.624 N029.40.33.652,W082.53.45.338 N030.24.13.311,W083.12.32.713 N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851
polygon: N032.33.51.413,W081.56.18.171 N032.33.14.921,W081.56.31.051 N032.19.28.980,W082.10.08.014 N032.10.00.005,W082.20.00.010 N031.54.50.000,W082.44.30.008 N032.44.00.002,W083.33.40.000 N033.00.00.000,W083.47.08.428 N033.00.00.000,W081.50.39.504 N032.53.29.998,W081.50.37.007 N032.37.59.119,W081.54.50.737
polygon: N031.40.47.157,W084.09.12.369 N031.37.59.436,W084.32.17.506 N033.00.00.000,W084.42.56.107 N033.00.00.000,W083.47.08.428 N032.44.00.002,W083.33.40.000 N031.54.50.000,W082.44.30.008 N031.40.59.995,W083.06.45.011
polygon: N032.14.26.041,W086.08.15.216 N033.00.00.000,W086.28.24.931 N033.00.00.000,W084.42.56.107 N031.37.59.434,W084.32.17.515 N031.32.18.816,W085.18.24.466
point: N030.34.40.965,W086.28.25.957
label: 11 Brewton FL240-FL340
label: 124.475
point: N028.25.05.801,W086.05.26.675
label: 30 Nepta SFC-FL360
label: 135.925
point: N031.07.27.525,W084.42.49.212
label: ZJX 34 Seminole FL240-FL360
label: 128.075
point: N029.41.04.408,W083.36.32.999
label: ZJX 17 Perry FL240-FL340
label: 135.625
point: N028.40.22.366,W082.48.27.630
label: ZJX 16 Mayo FL270-FL340
label: 125.175
point: N032.00.09.351,W087.06.06.880
label: ZTL 11 Monroeville High
label: 128.025
point: N030.44.30.005,W088.35.15.524
label: ZHU 63 Mobile FL240-FL340
label: 125.775
point: N029.19.28.701,W088.48.30.188
label: ZHU 24 Leeville 110-FL340
label: 132.175
point: N027.36.46.781,W081.51.21.540
label: ZMA 64 Avon FL240-FL350
label: 126.525
point: N027.11.54.849,W082.30.06.547
label: ZMA 25 Fort Myers FL240+
label: 128.225
point: N027.09.56.016,W084.22.43.893
label: ZMA 89 Frosty SFC-UNL
label: 124.825
point: N028.01.26.848,W083.51.16.513
label: ZMA 08 Cigar SFC-UNL
label: 133.900
point: N027.36.39.175,W088.37.36.870
label: ZHU 72 Ocean East
label: 135.775
point: N031.18.46.123,W082.18.08.567
label: ZJX 50 Alma FL240-FL340
label: 135.975
point: N031.15.05.210,W083.28.01.070
label: ZJX 33 Geneva FL240-FL360
label: 125.050
point: N030.00.12.192,W082.30.42.031
label: ZJX 78 Lake City FL240-FL340
label: 133.875
point: N032.30.53.299,W082.39.40.561
label: ZTL 20 Dublin FL240-FL340
label: 126.425
point: N032.17.31.993,W083.53.46.367
label: ZTL 22 Macon
label: 119.375
point: N032.01.33.438,W085.12.14.119
label: ZTL 10 LaGrange
label: 125.575
```

## Low sectors and neighbors

Below the dashed line in 28 (the strip next to 88), 28 owns SFC-100 and 88 owns 101-FL270.

```videomap Low sectors
file: videomaps/ZJX-stars.mappack
map: ZJX LOW TEST
map: State Lines
width: 100%
extent: N033.00.00.000,W089.30.00.000 N026.40.00.000,W081.40.00.000

polygon: N031.42.01.871,W085.53.14.967 N031.13.03.443,W085.31.55.657 N030.43.30.220,W085.40.21.526 N030.42.51.851,W085.09.51.476 N030.18.46.649,W084.46.47.802 N030.00.58.968,W084.31.40.224 N029.50.52.962,W084.24.13.874 N029.43.17.508,W084.19.51.511 N029.43.00.826,W084.20.20.472 N029.42.16.793,W084.19.53.506 N029.42.29.329,W084.39.54.911 N029.41.11.778,W084.40.46.985 N029.38.52.811,W084.43.30.655 N029.32.53.812,W084.55.54.566 N029.32.11.738,W085.01.47.942 N029.32.27.917,W085.04.46.470 N029.36.43.481,W085.13.03.958 N029.36.20.840,W085.22.03.302 N029.38.07.544,W085.24.54.414 N029.55.29.503,W085.41.26.617 N029.57.54.536,W085.55.56.982 N029.58.04.198,W088.01.21.730 N030.13.25.396,W088.01.12.428 N030.30.45.187,W087.54.45.572 N030.37.47.921,W087.54.45.572 N030.40.59.909,W087.48.18.742 N030.41.12.707,W087.43.21.176 N030.41.30.005,W087.43.00.001 N030.57.36.511,W087.39.08.244 N031.02.59.996,W087.35.20.004 N031.16.50.002,W087.24.00.007 N031.25.33.960,W087.17.35.698 N031.34.26.137,W086.30.26.942
polygon: N031.52.20.368,W084.59.06.987 N032.05.30.842,W083.47.52.339 N032.07.04.252,W083.33.39.954 N030.36.30.302,W083.35.38.512 N030.38.44.729,W084.02.10.626 N030.19.17.973,W084.47.18.431 N030.42.51.851,W085.09.51.476 N030.43.30.220,W085.40.21.526 N031.13.03.443,W085.31.55.657 N031.42.01.871,W085.53.14.967
polygon: N030.37.18.463,W083.45.28.098 N030.36.30.302,W083.35.38.512 N030.23.12.264,W083.33.39.618 N029.47.48.214,W083.05.53.239 N029.48.14.040,W082.53.59.071 N029.28.11.820,W082.53.59.071 N029.16.14.802,W084.02.10.748 N029.16.20.792,W084.04.00.577 N029.42.16.793,W084.19.53.506 N029.42.16.405,W084.19.16.313 N029.50.52.962,W084.24.13.874 N030.00.58.968,W084.31.40.224 N030.19.17.973,W084.47.18.431 N030.38.44.729,W084.02.10.626
polygon: N032.07.12.926,W083.32.20.809 N032.06.58.028,W083.30.00.166 N032.26.50.006,W082.38.45.010 N032.17.18.071,W082.12.08.366 N032.17.36.842,W082.11.50.405 N032.17.27.506,W082.11.23.734 N032.01.17.620,W081.59.44.455 N031.23.19.205,W082.00.14.198 N031.00.11.974,W081.46.50.768 N030.48.04.295,W081.42.08.093 N030.35.55.667,W081.54.46.256 N030.47.22.762,W082.37.55.708 N030.36.55.908,W082.37.55.708 N030.36.56.137,W083.35.37.946 N032.07.04.252,W083.33.39.954
polygon: N028.10.00.005,W084.30.00.000 N028.03.45.493,W084.37.00.091 N028.02.39.844,W084.56.35.491 N027.29.45.146,W085.15.26.258 N027.00.12.715,W086.00.04.338 N027.30.00.000,W087.41.00.002 N028.08.29.998,W088.00.00.000 N029.34.30.004,W088.00.49.986 N029.58.00.001,W088.01.30.007 N029.58.01.787,W085.55.43.964 N029.55.46.423,W085.41.21.041 N029.38.07.544,W085.25.06.499 N029.36.30.542,W085.22.07.972 N029.36.49.946,W085.13.19.776 N029.32.31.157,W085.04.53.911 N029.32.11.738,W085.01.55.384 N029.32.57.044,W084.55.50.858 N029.38.52.811,W084.43.34.388 N029.41.08.552,W084.40.43.277 N029.42.19.634,W084.40.06.089 N029.42.26.280,W084.19.38.694 N028.45.21.733,W083.43.59.851 N028.33.10.584,W084.00.21.834
polygon: N029.12.28.518,W082.53.01.460 N029.15.51.824,W083.55.09.404 N029.17.22.322,W083.55.04.469 N029.16.14.802,W084.02.10.748 N029.28.11.820,W082.53.59.071
polygon: N030.36.56.137,W083.35.37.946 N030.36.55.908,W082.37.55.708 N030.47.22.762,W082.37.55.708 N030.35.55.667,W081.54.46.256 N030.28.39.389,W081.59.14.680 N029.56.59.755,W081.58.30.050 N029.55.56.014,W081.58.12.613 N030.03.00.533,W082.17.05.932 N029.47.32.078,W082.40.09.602 N029.48.18.702,W082.53.59.485 N029.47.48.214,W083.05.53.239 N030.23.12.264,W083.33.39.618
polygon: N027.57.00.004,W082.39.27.004 N027.57.00.004,W082.56.29.998 N028.23.57.210,W083.30.44.798 N028.32.53.002,W084.00.36.007 N028.32.50.165,W084.01.22.260 N028.46.19.603,W083.45.37.490 N029.16.20.792,W084.04.00.577 N029.12.28.518,W082.53.01.460 N029.11.58.582,W082.52.59.552 N029.12.06.718,W082.52.36.420 N028.44.28.738,W082.42.53.273 N028.23.34.303,W082.39.39.859
polygon: N028.09.45.000,W081.54.42.991 N027.57.00.738,W082.23.10.457 N027.57.00.004,W082.39.25.027 N028.23.34.303,W082.39.39.859 N028.44.28.738,W082.42.53.273 N029.12.40.788,W082.52.48.403 N029.12.28.518,W082.53.01.460 N029.27.32.508,W082.53.59.071 N029.48.18.702,W082.53.59.485 N029.47.32.078,W082.40.09.602 N029.49.03.697,W082.37.53.064 N029.17.32.867,W082.30.44.248 N028.41.19.532,W082.21.48.611 N028.34.57.811,W081.47.14.733 N028.11.05.996,W081.51.43.996
polygon: N030.48.04.295,W081.42.08.093 N031.00.11.974,W081.46.50.768 N031.23.19.205,W082.00.14.198 N032.01.08.157,W081.59.44.579 N032.03.32.130,W081.24.00.000 N030.33.25.143,W081.24.00.000 N030.32.01.825,W081.57.10.244 N030.35.55.086,W081.54.46.861
polygon: N032.01.08.155,W081.59.44.455 N032.17.27.506,W082.11.23.734 N032.17.36.842,W082.11.50.405 N032.33.45.000,W081.56.00.002 N032.54.00.994,W081.50.29.015 N033.06.00.000,W081.50.35.273 N033.06.00.000,W081.24.00.000 N032.03.32.130,W081.24.00.000
polygon: N031.46.41.210,W085.29.41.058 N031.25.36.505,W087.17.33.835 N031.16.50.600,W087.24.01.045 N031.31.15.002,W087.48.59.998 N031.30.59.998,W088.19.29.989 N032.19.49.998,W088.20.49.996 N032.30.30.006,W088.06.40.014 N032.24.15.001,W086.25.45.008 N032.29.24.994,W086.15.09.997 N032.14.14.996,W086.08.30.012 N032.13.29.993,W085.56.49.992 N032.00.30.006,W085.41.44.992
polygon: N033.00.30.006,W084.43.00.001 N031.57.10.001,W084.34.45.012 N031.46.41.210,W085.29.41.058 N032.00.30.006,W085.41.44.992 N032.13.29.993,W085.56.49.992 N032.14.14.996,W086.08.30.012 N032.29.24.994,W086.15.09.997 N033.04.20.006,W086.10.50.005 N033.06.00.000,W086.09.27.389 N033.06.00.000,W084.43.43.557
polygon: N033.06.00.000,W084.43.43.557 N033.06.00.000,W083.52.08.643 N032.44.00.002,W083.33.00.011 N032.16.40.004,W083.05.59.993 N032.07.30.000,W083.29.45.002 N032.07.23.243,W083.33.58.212 N032.05.39.271,W083.47.06.756 N031.57.10.001,W084.34.45.012
polygon: N033.00.00.000,W082.41.59.989 N032.53.15.004,W082.39.44.993 N032.37.15.002,W082.40.06.996 N032.27.02.551,W082.38.46.655 N032.16.40.004,W083.05.59.993 N032.44.00.002,W083.33.00.011 N033.06.00.000,W083.52.08.643 N033.06.00.000,W082.44.27.532
polygon: N032.54.04.223,W081.50.33.958 N032.33.37.667,W081.56.31.013 N032.17.37.584,W082.11.52.526 N032.27.02.551,W082.38.46.655 N032.37.15.002,W082.40.06.996 N032.53.15.004,W082.39.44.993 N033.06.00.000,W082.44.27.508 N033.06.00.000,W081.50.38.626
polygon: N031.31.15.002,W087.48.59.998 N031.21.30.002,W087.33.00.011 N031.16.50.280,W087.24.00.544 N030.57.30.002,W087.39.29.999 N030.41.28.482,W087.43.16.746 N030.40.59.995,W087.48.30.002 N030.37.59.999,W087.54.59.990 N030.30.45.187,W087.54.45.572 N030.13.25.396,W088.01.12.428 N030.09.09.704,W088.01.20.634 N030.09.00.000,W088.04.45.012 N030.12.00.004,W088.09.49.993 N030.08.55.000,W088.25.30.011 N030.10.59.995,W088.41.00.002 N030.00.00.000,W089.01.59.999 N030.00.00.000,W089.18.18.000 N029.55.19.999,W089.29.59.010 N029.53.25.613,W089.36.00.000 N030.21.28.425,W089.36.00.000 N030.39.00.000,W088.58.59.988 N031.00.00.000,W088.41.00.002 N031.21.30.002,W088.58.29.993 N031.32.49.999,W088.54.00.007 N031.30.59.998,W088.19.29.989
polygon: N029.55.19.999,W089.29.59.010 N030.00.00.000,W089.18.18.000 N030.00.00.000,W089.01.59.999 N030.11.01.000,W088.41.39.995 N030.10.09.995,W088.31.30.007 N030.08.55.000,W088.25.30.011 N030.12.00.004,W088.09.49.993 N030.09.15.998,W088.01.30.007 N029.58.11.456,W088.01.30.007 N029.58.11.456,W088.01.49.616 N029.04.28.024,W088.00.41.283 N028.08.30.598,W088.00.05.293 N028.12.29.995,W088.35.00.010 N028.14.53.999,W088.50.00.010 N028.15.59.998,W089.00.00.000 N028.15.59.998,W089.36.00.000 N029.53.21.740,W089.36.00.000
polygon: N027.05.43.930,W081.54.14.872 N026.53.38.832,W081.40.00.000 N026.40.00.000,W081.40.00.000 N026.40.00.000,W082.17.56.720 N027.04.44.602,W081.59.06.004 N027.05.29.201,W081.59.38.938
polygon: N027.30.00.000,W085.14.58.628 N027.39.16.196,W085.09.44.773 N027.30.45.479,W084.22.43.172 N027.27.14.908,W083.07.43.784 N026.40.00.000,W083.03.21.003 N026.40.00.000,W085.31.46.374 N026.59.34.129,W086.00.38.827
polygon: N028.02.55.117,W083.04.05.136 N027.56.59.645,W082.56.26.513 N027.57.10.844,W082.22.18.857 N027.25.18.739,W082.14.20.119 N027.04.44.602,W081.59.06.004 N026.40.00.000,W082.17.56.720 N026.40.00.000,W083.03.21.003 N027.27.14.908,W083.07.43.784 N027.27.18.979,W083.09.10.847 N028.10.06.173,W083.13.16.898
polygon: N028.03.56.002,W084.36.46.001 N028.09.52.999,W084.30.02.995 N028.32.57.138,W084.00.38.409 N028.23.59.675,W083.31.00.180 N028.10.06.301,W083.13.16.910 N027.27.18.979,W083.09.10.847 N027.30.45.479,W084.22.43.172 N027.39.16.196,W085.09.44.773 N028.02.34.001,W084.56.36.010
polygon: N027.10.19.794,W082.03.14.072 N027.25.18.739,W082.14.20.119 N027.57.17.508,W082.22.20.526 N028.16.21.384,W081.40.00.000 N026.53.37.485,W081.40.00.000 N027.05.43.930,W081.54.14.872 N027.05.30.142,W081.59.18.247 N027.07.04.721,W081.59.21.330 N027.07.36.383,W081.52.30.205 N027.12.00.936,W082.00.32.551
polygon: N028.08.11.859,W088.00.00.000 N026.40.00.000,W088.00.00.000 N026.40.00.000,W089.30.00.000 N028.15.42.001,W089.30.00.000 N028.15.42.001,W089.00.01.120
polygon: N027.49.48.000,W087.51.00.000 N027.29.59.683,W087.41.00.174 N027.00.00.000,W086.00.00.000 N026.40.00.000,W085.30.30.000 N026.40.00.000,W088.00.00.000 N028.08.24.000,W088.00.00.000
polygon: N028.59.34.292,W081.42.08.093 N028.51.37.718,W081.43.56.997 N028.51.50.998,W081.44.03.008 N028.35.15.503,W081.47.11.415 N028.41.35.130,W082.21.33.917 N029.17.37.012,W082.30.26.731 N029.48.55.632,W082.37.32.778 N030.02.40.432,W082.17.03.584 N029.55.34.493,W081.58.06.475
point: N030.34.16.554,W086.28.14.389
label: 10 Crestview SFC-FL230
label: 120.200
point: N031.27.32.657,W084.38.33.391
label: 12 Albany SFC-FL230
label: 125.750
point: N029.55.55.965,W083.50.06.472
label: 28 Tallahassee SFC-FL230
label: 127.800
point: N031.42.13.681,W082.47.05.786
label: 29 Waycross SFC-FL230
label: 127.575
point: N028.25.05.801,W086.05.26.675
label: 30 Nepta SFC-FL360
label: 135.925
point: N029.22.27.415,W083.10.12.026
label: 28 SFC-100 / 88 101-FL270
point: N030.13.06.398,W082.42.18.530
label: ZJX 77 Taylor SFC-FL230
label: 125.375
point: N028.38.40.870,W083.18.16.279
label: ZJX 88 Darbs SFC-FL270
label: 128.050
point: N028.58.17.728,W082.36.52.200
label: ZJX 14 Cedar Key SFC-FL260
label: 135.750
point: N031.11.45.589,W081.38.46.242
label: ZJX 53 Brunswick SFC-090 / 54 Jekyll 100-FL230
label: 126.750 / 124.675
point: N032.26.32.358,W081.43.32.992
label: ZJX 73 Allendale SFC-FL230
label: 132.925
point: N031.53.35.608,W086.57.55.015
label: ZTL 14 Maxwell Low
label: 132.250
point: N032.21.49.995,W085.24.53.900
label: ZTL 09 Tiroe Low
label: 120.450
point: N032.30.20.003,W083.59.17.116
label: ZTL 21 South Departure Low
label: 134.500
point: N032.40.37.502,W083.04.51.166
label: ZTL 19 Sinca Low
label: 123.950
point: N032.45.15.003,W082.16.32.005
label: ZTL 24 Augusta Low
label: 128.100
point: N030.43.43.545,W088.18.50.075
label: ZHU 25 Brookley SFC-FL230
label: 127.650
point: N029.19.28.701,W088.48.30.188
label: ZHU 30 SFC-100 / 24 Leeville 110+
label: 134.900 / 132.175
point: N026.53.52.739,W081.54.51.851
label: ZMA 24 Fort Myers to FL230
label: 132.400
point: N027.09.56.016,W084.22.43.893
label: ZMA 89 Frosty SFC-UNL
label: 124.825
point: N027.12.54.915,W082.36.38.493
label: ZMA 07 Sarasota to FL270
label: 132.350
point: N028.01.26.848,W083.54.11.991
label: ZMA 08 Cigar SFC-UNL
label: 133.900
point: N027.40.49.437,W081.58.59.903
label: ZMA 67 Lakeland to FL230
label: 127.200
point: N027.24.31.249,W088.45.00.000
label: ZHU 30 Offshore East SFC-100 / 72 Ocean East 110+
label: 134.900 / 135.775
point: N027.08.15.234,W087.22.56.558
label: ZHU 72 Ocean East SFC-UNL
label: 135.775
point: N029.09.19.458,W082.06.41.698
label: ZJX 15 Ocala SFC-FL260
label: 133.325
```

## Approach controls

TRACON strata from SOP 3.7. P31 and VPS: north part SFC-100, south part SFC-FL230. North of the ZJX line the OZR area is OZR SFC-100 with ZTL above, except its east corner where ZJX owns 110-FL230. The West lows are outlined with their sector numbers for orientation.

```videomap Approach controls
file: videomaps/ZJX-stars.mappack
map: ZJX LOW TEST
map: State Lines
width: 100%
extent: N033.00.00.000,W089.30.00.000 N026.40.00.000,W081.40.00.000

polygon: N030.42.51.906,W087.16.57.884 N030.44.01.003,W086.54.59.990 N030.38.46.000,W086.54.59.990 N030.33.00.000,W086.53.21.132 N030.33.00.000,W087.44.33.541 N030.41.30.005,W087.43.00.001 N030.42.51.174,W087.17.11.844 N030.40.59.995,W087.17.06.014
polygon: N030.19.30.997,W086.51.29.988 N030.20.16.001,W086.48.00.011 N030.09.59.998,W086.48.00.011 N030.09.59.998,W086.55.55.006 N030.01.54.998,W087.05.00.010 N029.57.00.004,W087.05.00.010 N029.54.00.000,W087.15.00.000 N029.53.29.998,W087.24.00.007 N029.55.29.996,W087.31.59.999 N029.58.00.001,W087.37.59.992 N030.02.21.001,W087.43.36.008 N030.09.15.998,W088.01.30.007 N030.10.40.001,W087.59.55.000 N030.10.54.998,W087.58.19.996 N030.10.49.998,W087.48.40.000 N030.33.00.000,W087.44.33.541 N030.33.00.000,W086.53.21.132 N030.38.46.000,W086.54.59.990 N030.26.30.998,W086.51.29.988
polygon: N030.37.59.999,W087.54.59.990 N030.40.59.995,W087.48.30.002 N030.41.30.005,W087.43.00.001 N030.10.49.998,W087.48.40.000 N030.10.54.998,W087.58.19.996 N030.10.40.001,W087.59.55.000 N030.09.15.998,W088.01.30.007 N030.13.14.999,W088.01.30.007 N030.30.59.998,W087.54.59.990
polygon: N030.43.30.077,W086.20.14.012 N030.42.49.035,W086.44.01.823 N030.44.03.001,W086.44.03.998 N030.42.48.917,W086.44.05.830 N030.42.46.001,W086.45.44.989 N030.42.16.002,W086.46.59.999 N030.53.20.000,W086.46.59.999 N031.00.00.000,W086.43.59.988 N031.07.59.999,W086.34.45.012 N031.07.59.999,W086.24.00.007 N031.02.15.000,W086.24.59.990 N031.03.05.998,W086.04.34.000 N030.42.13.997,W085.56.00.002 N030.41.01.000,W086.05.10.007 N030.43.46.002,W086.10.30.011 N030.43.30.149,W086.20.11.397 N030.44.28.997,W086.20.13.002
polygon: N030.43.30.077,W086.20.14.012 N030.43.46.002,W086.10.30.011 N030.41.01.000,W086.05.10.007 N030.24.01.001,W085.56.00.002 N029.58.00.001,W085.56.00.002 N029.58.00.001,W086.00.00.000 N029.30.00.000,W086.00.00.000 N029.30.00.000,W086.48.00.011 N030.20.16.001,W086.48.00.011 N030.19.30.997,W086.51.29.988 N030.26.30.998,W086.51.29.988 N030.38.46.000,W086.54.59.990 N030.42.46.001,W086.45.44.989 N030.42.48.842,W086.44.08.368 N030.42.02.002,W086.44.06.990 N030.42.48.917,W086.44.05.830 N030.43.30.007,W086.20.16.589 N030.42.32.000,W086.20.15.007
polygon: N029.32.07.998,W085.02.38.011 N029.32.26.002,W085.04.46.992 N029.36.42.998,W085.13.09.012 N029.36.24.001,W085.22.03.990 N029.38.09.002,W085.24.49.993 N029.55.29.996,W085.41.22.002 N029.58.00.001,W085.56.00.002 N030.24.01.001,W085.56.00.002 N030.41.01.000,W086.05.10.007 N030.44.10.000,W085.41.59.989 N030.43.19.996,W085.09.44.993 N030.19.00.005,W084.46.59.999 N029.50.41.003,W084.22.12.011 N029.42.30.002,W084.20.00.010 N029.42.30.002,W084.39.59.990 N029.41.13.999,W084.40.47.014 N029.38.56.004,W084.43.34.993 N029.32.57.998,W084.55.53.990
polygon: N030.42.13.997,W085.56.00.002 N031.03.05.998,W086.04.34.000 N031.02.15.000,W086.24.59.990 N031.07.59.999,W086.24.00.007 N031.07.59.999,W086.34.45.012 N031.34.55.999,W086.30.27.986 N031.52.30.000,W084.59.23.003 N031.17.59.996,W084.45.29.992 N030.58.30.000,W084.48.59.998 N030.41.19.003,W085.07.57.986 N030.43.19.996,W085.09.44.993 N030.44.10.000,W085.39.59.990
polygon: N030.38.34.998,W084.02.14.993 N030.37.00.001,W083.43.59.988 N030.36.44.996,W083.33.59.998 N030.09.59.998,W083.32.55.014 N030.09.59.998,W083.39.59.990 N030.04.00.005,W083.46.59.999 N029.56.30.005,W083.46.59.999 N029.52.42.932,W083.53.16.472 N029.55.19.999,W083.54.58.014 N029.52.39.922,W083.53.21.462 N029.46.56.996,W084.02.50.014 N029.50.41.003,W084.22.12.011 N030.19.00.005,W084.46.59.999
polygon: N030.02.59.003,W083.43.39.004 N030.05.13.485,W083.45.34.269 N030.09.59.998,W083.39.59.990 N030.09.59.998,W083.32.55.014 N030.07.14.995,W083.32.50.014 N030.01.03.789,W083.40.59.199
polygon: N030.41.37.434,W083.55.55.710 N031.06.59.411,W084.07.54.527 N031.07.26.641,W083.57.57.035 N031.08.21.232,W083.58.19.693 N031.15.48.492,W083.44.30.502 N031.31.54.210,W083.38.00.845 N031.34.11.798,W082.59.54.560 N031.12.54.803,W082.38.53.030 N031.01.34.057,W082.38.53.056 N030.34.26.137,W082.37.52.000 N030.36.59.141,W083.43.56.446
polygon: N031.45.45.004,W085.35.00.010 N031.42.13.000,W085.53.21.005 N031.34.55.999,W086.30.27.986 N031.50.30.001,W086.27.45.007 N031.59.30.001,W085.58.59.988 N032.00.30.006,W085.41.44.992 N031.46.45.998,W085.29.45.002
polygon: N031.46.45.998,W085.29.45.002 N032.00.30.006,W085.41.44.992 N031.49.41.002,W085.14.21.988
polygon: N031.42.01.871,W085.53.14.967 N031.13.03.443,W085.31.55.657 N030.43.30.220,W085.40.21.526 N030.42.51.851,W085.09.51.476 N030.18.46.649,W084.46.47.802 N030.00.58.968,W084.31.40.224 N029.50.52.962,W084.24.13.874 N029.43.17.508,W084.19.51.511 N029.43.00.826,W084.20.20.472 N029.42.16.793,W084.19.53.506 N029.42.29.329,W084.39.54.911 N029.41.11.778,W084.40.46.985 N029.38.52.811,W084.43.30.655 N029.32.53.812,W084.55.54.566 N029.32.11.738,W085.01.47.942 N029.32.27.917,W085.04.46.470 N029.36.43.481,W085.13.03.958 N029.36.20.840,W085.22.03.302 N029.38.07.544,W085.24.54.414 N029.55.29.503,W085.41.26.617 N029.57.54.536,W085.55.56.982 N029.58.04.198,W088.01.21.730 N030.13.25.396,W088.01.12.428 N030.30.45.187,W087.54.45.572 N030.37.47.921,W087.54.45.572 N030.40.59.909,W087.48.18.742 N030.41.12.707,W087.43.21.176 N030.41.30.005,W087.43.00.001 N030.57.36.511,W087.39.08.244 N031.02.59.996,W087.35.20.004 N031.16.50.002,W087.24.00.007 N031.25.33.960,W087.17.35.698 N031.34.26.137,W086.30.26.942
polygon: N031.52.20.368,W084.59.06.987 N032.05.30.842,W083.47.52.339 N032.07.04.252,W083.33.39.954 N030.36.30.302,W083.35.38.512 N030.38.44.729,W084.02.10.626 N030.19.17.973,W084.47.18.431 N030.42.51.851,W085.09.51.476 N030.43.30.220,W085.40.21.526 N031.13.03.443,W085.31.55.657 N031.42.01.871,W085.53.14.967
polygon: N030.37.18.463,W083.45.28.098 N030.36.30.302,W083.35.38.512 N030.23.12.264,W083.33.39.618 N029.47.48.214,W083.05.53.239 N029.48.14.040,W082.53.59.071 N029.28.11.820,W082.53.59.071 N029.16.14.802,W084.02.10.748 N029.16.20.792,W084.04.00.577 N029.42.16.793,W084.19.53.506 N029.42.16.405,W084.19.16.313 N029.50.52.962,W084.24.13.874 N030.00.58.968,W084.31.40.224 N030.19.17.973,W084.47.18.431 N030.38.44.729,W084.02.10.626
polygon: N032.07.12.926,W083.32.20.809 N032.06.58.028,W083.30.00.166 N032.26.50.006,W082.38.45.010 N032.17.18.071,W082.12.08.366 N032.17.36.842,W082.11.50.405 N032.17.27.506,W082.11.23.734 N032.01.17.620,W081.59.44.455 N031.23.19.205,W082.00.14.198 N031.00.11.974,W081.46.50.768 N030.48.04.295,W081.42.08.093 N030.35.55.667,W081.54.46.256 N030.47.22.762,W082.37.55.708 N030.36.55.908,W082.37.55.708 N030.36.56.137,W083.35.37.946 N032.07.04.252,W083.33.39.954
point: N030.35.53.000,W087.19.06.186
label: P31 SFC-100
point: N030.17.14.500,W087.17.43.483
label: P31 SFC-FL230
point: N030.22.59.000,W087.52.09.954
label: MOB SFC-090 / P31 100-FL230
point: N030.56.40.000,W086.23.42.763
label: VPS SFC-100
point: N030.03.59.999,W086.22.00.007
label: VPS SFC-FL230
point: N030.06.08.001,W085.15.52.932
label: PAM SFC-FL230
point: N031.12.59.998,W085.40.10.434
label: OZR SFC-100
point: N030.14.30.001,W084.08.05.450
label: TLH SFC-100
point: N030.06.14.240,W083.39.16.732
label: TLH SFC-030
point: N031.04.16.734,W083.22.45.373
label: VLD SFC-100
point: N031.48.38.000,W085.59.43.708
label: OZR SFC-100 (ZTL above)
point: N031.55.05.504,W085.32.32.471
label: OZR SFC-100 / ZJX 110-FL230
point: N031.05.29.998,W087.05.27.778
label: 10
point: N031.12.04.862,W084.18.59.257
label: 12
point: N029.49.28.407,W083.32.55.414
label: 28
point: N031.27.43.188,W082.26.50.705
label: 29
```

## Sector procedures

Each sector's general procedures and descent table, from SOP chapter 9. Only the sectors you are working are shown. BDRY means the boundary with the named facility.

::: if tcp:11
### 11 Brewton (FL240-FL340)

- Works traffic to and from Florida from the west, and arrivals to P31 and VPS.
- Seminole (34) and Perry (17) have control for descent 20 NM from the common boundary.
- TRACON tops: P31 and VPS work SFC-10,000 in the north part and SFC-FL230 in the south part (PNS, NPA, DTS, the coast). PAM (Tyndall, ECP) is SFC-FL230 (SOP), so it works its departures up to FL230.
- Altimeters: add KPNS KVPS KECP KDHN with AR (e.g. AR KPNS); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB GNV JAX SFB | over/south of CABLO | BDRY AOB FL350 | 17/34 have control for descent 20 NM from BDRY |
| PNS VPS | - | Handoff to 10 | 10 has control for turns and descents |
| ATL | HOBTT# / GNDLF# | BDRY AOB FL340 | Departures west of TLH AOB FL270 |
| GPT | - | BDRY AOB FL300 descending to FL240 | ZHU BDRY |
| JAN | - | BDRY AOB FL340 | ZHU BDRY |
| MGM | - | BDRY AOB FL230 descending to 11,000 | Handoff to 10 |
| MSY NEW NBG | SJI / GPT.MNSTR# | BDRY AOB FL320 | ZHU BDRY |

::: endif tcp:11

::: if tcp:30
### 30 Nepta (SFC-FL360)

- The gulf from the surface to FL360. Perry (17) has control for turns and descents on aircraft entering from 30.
- TRACON tops: P31 and VPS work SFC-10,000 in the north part and SFC-FL230 in the south part (PNS, NPA, DTS, the coast). PAM (Tyndall, ECP) is SFC-FL230 (SOP), so it works its departures up to FL230.
- You hand traffic leaving into Miami Center (R06, R08, R89) yourself. Over the gulf the ZJX/ZMA line is the one on your ZJX maps; the Miami maps draw it about 40 nm further west. Westbound traffic past Pensacola and over the western gulf goes to Houston Center (H25, H30).
- Altimeters: add KPNS KVPS KECP KTLH with AR (e.g. AR KPNS); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| MCO | PRICY# | Descend via |  |
| MSY complex | - | BDRY AOB FL320 | ZHU BDRY |
| GPT | - | BDRY AOB FL300 descending to FL240 | ZHU BDRY |
| TPA complex | - | BDRY AOB FL330 | ZMA BDRY |

::: endif tcp:30

::: if tcp:21
### 21 Enterprise (FL350+)

- Over 11 Brewton; same traffic flows as 11 in the flight levels.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| DAB GNV JAX SFB | over/south of CABLO | BDRY AOB FL350 | 17/34 have control for descent |
| ATL | HOBTT# / GNDLF# | BDRY AOB FL340 |  |
| GPT JAN MSY NEW NBG | - | Descend to FL350, HO 11 |  |

::: endif tcp:21

::: if tcp:31
### 31 St. George (FL370+)

- Over 30 Nepta.
- You hand traffic leaving into Miami Center (R06, R08, R89) yourself. Over the gulf the ZJX/ZMA line is the one on your ZJX maps; the Miami maps draw it about 40 nm further west. Westbound traffic past Pensacola and over the western gulf goes to Houston Center (H25, H30).

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| MCO | PRICY# | Descend via |  |
| MSY complex | - | BDRY AOB FL320 | Descend FL370, HO 30 |
| GPT | - | BDRY AOB FL300 descending to FL240 | Descend FL370, HO 30 |
| TPA complex | - | BDRY AOB FL330 | Descend FL370, HO 30 |

::: endif tcp:31

::: if tcp:10
### 10 Crestview (SFC-FL230)

- Works F11 and DAB departures to the north and JAX TRACON arrivals via the POGIE/QUBEN arrivals.
- Turbojets AOB FL230 landing in F11: ISM/ORL via BITTE.JAFAR / CTY..OCF.LEESE or BAYNE.PRICY / PIE.MINEE; MCO via JAMIZ.GRNCH / CTY..OCF.LEESE or BAYNE.PRICY / PIE.MINEE.
- P31 arrivals: from the west AOA 11,000 cross the P31 boundary AOB 13,000 descending to 11,000 at 250 kt via LOXLY (V241/V198 to PENSI); from the east AOB 14,000 descending to 11,000 via CEW.
- TRACON tops: P31 and VPS work SFC-10,000 in the north part and SFC-FL230 in the south part (PNS, NPA, DTS, the coast). PAM (Tyndall, ECP) is SFC-FL230 (SOP), so it works its departures up to FL230. You are flashed them right after takeoff.
- Altimeters: add KPNS KVPS KECP with AR (e.g. AR KPNS); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| PNS | - | BDRY at 11,000 | North side of P31 |
| TLH | - | BDRY at 11,000 | TLH APP BDRY |
| VPS | - | BDRY at 11,000 | VPS APP BDRY |
| OZR | - | BDRY at 11,000 | OZR APP BDRY |
| MGM | - | BDRY AOB FL230 descending to 11,000 | ZTL BDRY |

::: endif tcp:10

::: if tcp:12
### 12 Albany (SFC-FL230)

- Works arrivals to the Panhandle TRACONs.
- Waycross assumes the VAD RAPCON when it is closed.
- TRACON tops: TLH, OZR (Cairns, DHN) and VAD (Moody, VLD) release departures at 10,000. PAM (Tyndall, ECP) is SFC-FL230 (SOP), so it works its departures up to FL230. You are flashed them right after takeoff.
- ABY departures are yours: release them from the Releases list in Launch Control, clear them as filed with an initial altitude of at least 3,000.
- Altimeters: add KABY KDHN KECP KTLH KVLD with AR (e.g. AR KABY); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CSG MCN | - | BDRY AOB FL230 descending to 11,000 | A80 BDRY |
| LCQ | - | BDRY AOB 11,000 | JAX 29/77/79 BDRY |
| OZR | - | BDRY at 11,000 | OZR APP BDRY |
| PAM | - | BDRY at 11,000 | PAM APP BDRY |
| TLH | - | BDRY at 11,000 | TLH APP BDRY |
| VLD | - | BDRY at 11,000 | VAD APP BDRY |
| ABY | - | BDRY at 11,000 | Sector 12 BDRY |

::: endif tcp:12

::: if tcp:28
### 28 Tallahassee (SFC-FL230)

- Works arrivals to the TLH TRACON and VAD arrivals.
- With Taylor (77): northbound EVEN, southbound ODD.
- Has control for descent on TLH arrivals from Darbs at the southern boundary.
- TRACON tops: TLH and VAD (Moody, VLD) release departures at 10,000. PAM (Tyndall, ECP) is SFC-FL230 (SOP), so it works its departures up to FL230. You are flashed them right after takeoff.
- You own KFPY and KCTY. They are untowered: release departures from Launch Control.
- Altimeters: add KTLH KVLD KECP with AR (e.g. AR KTLH); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| LCQ | - | BDRY at 11,000 | Sector 77 BDRY |
| TLH | - | BDRY at 11,000 | TLH APP BDRY |
| VLD | - | BDRY at 11,000 | VAD APP BDRY |

::: endif tcp:28

::: if tcp:29
### 29 Waycross (SFC-FL230)

- Works departures and arrivals at the uncontrolled fields (AYS, VDI, MQW); usually opened off Baxley (79).
- With Taylor: northbound EVEN, southbound ODD. With Brunswick/Jekyll west of V267: northbound ODD, southbound EVEN.
- Assumes the VAD RAPCON when it is closed.
- TRACON tops: VAD (Moody, VLD) releases departures at 10,000. You are flashed them right after takeoff.
- You own KAYS, KVDI and KMQW. They are untowered: release departures from Launch Control.
- Altimeters: add KVLD KABY with AR (e.g. AR KVLD); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| JAX | OHDEA# | OHDEA at 12,000 |  |
| LCQ | - | BDRY at 11,000 | Sector 77 BDRY |
| SAV | - | BDRY at 11,000 | SAV APP BDRY |
| TLH | - | BDRY at 11,000 | TLH APP BDRY |
| VLD | - | BDRY at 11,000 | VAD APP BDRY |
| MCN | - | BDRY AOB FL230 descending to 11,000 | A80 BDRY |

::: endif tcp:29

## Altitude rules

- Between Tallahassee/Waycross and Taylor: northbound EVEN, southbound ODD.
- Waycross/Baxley with Brunswick/Jekyll west of V267: northbound ODD, southbound EVEN.
- Elsewhere the computer-run sectors keep cruise levels correct for direction of flight.

::: endif KDTS
::: endif tcp:10,tcp:12,tcp:28,tcp:29,tcp:11,tcp:30,tcp:21,tcp:31

::: if tcp:35,tcp:51,tcp:52,tcp:53,tcp:54,tcp:71,tcp:72,tcp:73,tcp:74
::: if KFLO
# ZJX North Area

All nine North Area sectors are consolidated on 71 Florence by default (71 is the area's primary position, SOP 1.4): 71 takes the lows 72, 73, 74, 54, 53 and the highs through 52 Metta, which takes 35 and 51. When more controllers join, sectors come off in that order.

Facility info sourced from the Virtual Jacksonville ARTCC (vZJX En Route SOP v1.4, effective 01/22/2026; CHS, SAV, MYR, CAE TRACON SOPs; ZTL-ZJX and ZDC-ZJX LOAs). Built for historical traffic.

| Sector | Name | Altitudes | Freq |
|---|---|---|---|
| 51 | Knemo | UH FL370+ | 120.125 |
| 35 | Torry | SFC-FL360 (offshore) | 134.850 |
| 52 | Metta | SFC-FL360 (coast/offshore) | 135.050 |
| 71 | Florence | LO SFC-FL230 | 133.450 |
| 72 | Columbia | LO SFC-FL230 | 124.700 |
| 73 | Allendale | LO SFC-FL230 | 132.925 |
| 74 | Charleston | LO SFC-FL230 | 134.375 |
| 54 | Jekyll | LO 100-FL230 | 124.675 |
| 53 | Brunswick | LO SFC-090 | 126.750 |

51 sits over 35 and 52. Above FL230 over 71-74 and 53/54 the airspace belongs to the East and South highs (66 Aiken, 47 Summer, 68 States, 50 Alma), not to North.

## Running this scenario
This file works through thousands of predefined routes which contain AI specific actions along them. Instead of working a single sector all by yourself, you work it with 20+ AI controllers around you so you don't feel alone. Please note the following while running the scenario:
1. This file is not perfect. Aircraft routing can be messed up. If you see a handoff/pointout you dont like, don't take it.
2. All AI controller pointouts are assumed to be accepted. There is no functionality to reject it.
3. If you vector someone off course, vector them towards their route and tell them to proceed on course. Do not clear them direct. They will proceed back to their route without doing any weird turns, so long as you turn them towards their route.
4. Avoid giving shortcuts to aircraft. That will ruin the Ai automation.
5. If this briefing does not make sense, read the actual SOP/LOAs on the vZJX website: https://zjxartcc.org
6. Aircraft may not spawn instantly when you first load in. If you want to rush things, you can fast forward. Please note: if you do not take the handoff, the AI automation actions will still take affect.
7. Act promptly while controlling. The AI will literally do it for you if you do not take the handoff. For each sector you have around a ~1-2 minute buffer to accept it before the AI does something on their own.
8. Reference to point 1: Departure aircraft routes are completely hidden. It only shows the SID out of that airport. This is a vice limitation; it does not mean that they are messed up. They will still fly all the way to their destination: thus point 3 and 4.
9. These ZJX files are developed solely for historical traffic. Overflights are not counted.
10. The AI controllers only know when to climb/descend/handoff/pointout. They do not separate aircraft. You are prone to getting stacks / conflicts handed to you.
11. Automated Information Transfer (AIT) procedures are NOT simulated in vice. The AI controllers will hand the aircraft to you, which you shall handoff to the next sector and switch the comms promptly.
12. Descend via may not work with some arrival aircraft. In that case, use a crossing restriction.
13. Best practices: Handoff ASAP, pointout when necessary, use the ERAM predicted track lines, and read the procedures!!!!!!!!!!!!!!!!!!!!!!!!!!!!

## Ultra-high and high sectors and neighbors

Labels show sector, strata (SOP v1.4 ch.1/7) and frequency. 51 Knemo sits over 35 and 52. Inland, above FL230, the North lows are overlain by the East/South highs shown here.

```videomap Ultra-high sectors FL370 and above
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N035.40.00.000,W083.40.00.000 N029.40.00.000,W076.30.00.000

polygon: N030.12.00.529,W079.17.06.857 N029.49.36.098,W079.53.36.845 N030.34.42.240,W079.41.28.842 N030.34.42.290,W079.41.46.518 N031.59.56.404,W079.17.44.246 N032.30.58.514,W079.08.26.304 N033.50.15.349,W078.23.18.449 N033.50.15.349,W078.08.25.728 N033.58.06.661,W078.06.54.914 N032.57.27.936,W076.46.20.996 N032.15.16.204,W077.00.43.945 N030.00.00.000,W077.00.14.299 N030.00.00.000,W077.13.00.001
polygon: N032.12.01.004,W076.48.59.008 N032.25.28.783,W076.30.00.000 N029.36.00.000,W076.30.00.000 N029.36.00.000,W076.51.42.698 N030.00.00.000,W077.00.14.299 N031.20.53.869,W077.00.32.029 N031.20.54.042,W076.59.45.197 N031.21.07.304,W077.00.32.080 N032.14.51.425,W077.00.43.855
polygon: N029.40.00.000,W076.52.25.419 N029.40.00.000,W077.57.26.282 N030.04.12.198,W077.56.11.659 N029.59.59.642,W077.13.00.038 N029.59.55.677,W076.59.13.179
polygon: N030.04.12.198,W077.56.11.659 N029.40.00.000,W077.57.26.282 N029.40.00.000,W078.45.44.776 N030.08.31.517,W078.40.54.091
polygon: N029.49.35.792,W079.53.36.656 N030.11.59.811,W079.17.02.926 N030.08.31.517,W078.40.54.091 N029.40.00.000,W078.45.44.776 N029.40.00.000,W079.56.29.057 N029.49.23.794,W079.53.56.147
polygon: N034.29.54.712,W078.43.05.207 N034.24.06.282,W078.41.29.998 N034.26.39.995,W078.45.00.000 N034.25.29.996,W079.20.00.010 N034.50.59.993,W079.54.59.990 N034.51.20.002,W080.08.50.006 N035.06.30.002,W080.00.00.000 N035.23.00.006,W079.48.15.008 N035.40.00.000,W079.46.48.669 N035.40.00.000,W077.37.13.165
polygon: N035.40.00.000,W076.30.00.000 N033.10.18.310,W076.30.00.000 N032.49.04.105,W076.44.27.654 N032.52.04.868,W076.48.38.254 N032.58.03.997,W076.46.45.991 N033.50.30.001,W077.55.58.764 N033.50.31.006,W078.09.39.024 N033.59.53.952,W078.22.39.468 N034.09.30.424,W078.21.33.394 N034.24.06.282,W078.41.29.998 N034.29.54.712,W078.43.05.207 N035.40.00.000,W077.37.31.831
polygon: N032.53.29.996,W081.50.36.707 N033.53.45.366,W081.50.21.844 N034.11.41.255,W081.38.53.372 N034.17.36.996,W081.34.28.013 N034.25.33.611,W081.14.24.486 N034.42.11.002,W080.34.41.002 N034.48.53.287,W080.15.45.172 N034.51.01.612,W080.08.34.065 N034.50.42.133,W079.55.06.017 N034.42.37.494,W079.43.56.795 N032.47.17.181,W080.51.34.869 N032.24.04.234,W081.23.38.720 N032.23.04.567,W081.24.34.502 N032.40.57.967,W081.54.01.988
polygon: N032.46.58.096,W080.51.46.061 N034.42.37.510,W079.43.56.780 N034.25.12.562,W079.20.04.487 N034.26.21.798,W078.45.05.614 N034.09.22.079,W078.21.52.468 N033.59.44.384,W078.22.54.714 N033.50.33.349,W078.10.13.042 N033.50.24.254,W078.23.34.092 N032.31.05.595,W079.08.42.853 N032.00.03.487,W079.18.00.914 N032.23.39.116,W080.13.31.861
polygon: N032.09.47.133,W082.19.47.076 N032.33.45.000,W081.56.00.002 N032.40.50.776,W081.53.50.147 N032.23.04.567,W081.24.34.502 N032.01.40.483,W081.30.01.840 N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.09.153,W081.33.30.131 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.521,W082.46.50.352 N031.40.32.931,W083.06.46.716
polygon: N030.22.05.187,W083.34.32.462 N030.21.33.450,W083.40.00.000 N031.40.52.524,W083.40.00.000 N031.40.52.525,W083.06.55.539 N030.56.13.575,W082.46.50.384 N030.27.26.461,W083.02.12.847 N030.24.26.856,W083.09.24.331
polygon: N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851 N030.56.13.564,W082.46.50.390 N030.44.43.753,W082.38.54.294 N030.21.27.166,W082.05.55.464 N029.40.00.000,W081.53.24.663 N029.40.00.000,W082.55.13.413 N030.24.11.946,W083.12.51.700
polygon: N030.16.13.801,W082.01.24.540 N030.27.48.891,W081.57.03.563 N030.49.09.239,W081.33.29.857 N030.33.41.402,W081.20.06.605 N030.34.56.035,W080.57.57.398 N030.34.42.292,W079.41.47.468 N029.40.00.000,W079.56.47.708 N029.40.00.000,W081.53.24.098 N030.11.53.470,W082.03.02.283
polygon: N031.27.56.128,W081.30.01.840 N032.01.40.483,W081.30.01.840 N032.23.04.567,W081.24.34.502 N032.24.04.234,W081.23.38.720 N032.47.03.116,W080.51.54.295 N032.23.39.116,W080.13.31.861 N032.00.03.501,W079.18.00.947 N030.34.42.342,W079.42.05.206 N030.34.58.253,W080.57.17.896 N030.33.41.399,W081.20.06.533 N030.49.09.543,W081.33.30.111 N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152
polygon: N034.43.24.894,W080.31.14.277 N034.17.36.996,W081.34.28.013 N033.59.07.004,W081.48.15.995 N033.53.20.000,W081.50.59.993 N033.47.52.994,W082.26.26.012 N034.32.49.999,W082.59.23.003 N035.04.59.995,W082.05.59.993 N035.14.00.002,W082.03.00.011 N035.21.30.002,W082.04.14.992 N035.35.10.007,W081.33.15.008 N035.40.00.000,W081.20.01.809 N035.40.00.000,W079.47.06.734 N035.23.06.434,W079.48.32.529 N035.06.40.444,W080.00.14.662 N034.51.11.243,W080.09.14.792
polygon: N032.41.03.894,W081.54.00.374 N032.33.45.000,W081.56.00.002 N032.26.00.002,W082.03.59.998 N032.17.30.005,W082.11.59.989 N032.10.00.005,W082.20.00.010 N031.54.50.000,W082.44.30.008 N032.44.00.002,W083.33.40.000 N032.51.31.248,W083.40.00.000 N034.07.49.013,W083.40.00.000 N034.32.49.999,W082.59.23.003 N033.47.52.994,W082.26.26.012 N033.53.20.000,W081.50.59.993 N032.53.29.998,W081.50.37.007
point: N031.40.31.854,W078.11.54.502
label: 51 Knemo FL370+
label: 120.125
point: N030.40.26.935,W076.45.11.582
label: ZWY 88 New York Oceanic (N88) 130.100
point: N029.49.58.578,W077.26.34.467
label: ZMA 19 Nucar SFC-UNL
label: 123.675
point: N029.52.26.970,W078.20.10.096
label: ZMA 18 Adoor SFC-UNL
label: 134.350
point: N029.54.38.951,W079.11.04.292
label: ZMA 17 Bgdog SFC-UNL
label: 128.650
point: N035.10.42.464,W079.01.23.785
label: ZDC 36 Raleigh FL240+
label: 118.925
point: N034.21.44.526,W077.31.38.459
label: ZDC 09 Dixon SFC-UNL
label: 118.825
point: N033.22.33.193,W081.11.16.186
label: ZJX 65 Ridgeway FL350+
label: 134.975
point: N033.21.41.911,W079.35.37.447
label: ZJX 48 Georgetown FL350+
label: 133.625
point: N031.24.35.049,W082.15.39.271
label: ZJX 49 Moultrie FL350+
label: 133.300
point: N031.15.05.209,W083.18.00.581
label: ZJX 32 Ozark FL370-UNL
label: 120.325
point: N030.02.05.981,W082.31.56.812
label: ZJX 87 Lawtey FL350+
label: 132.825
point: N030.12.40.219,W080.55.10.657
label: ZJX 76 Keystone FL350+
label: 135.450
point: N031.41.55.407,W080.26.43.250
label: ZJX 67 Hunter FL350+
label: 132.425
point: N034.40.24.454,W081.45.15.899
label: ZTL 28 High Rock FL350+
label: 125.025
point: N033.17.33.953,W082.45.23.130
label: ZTL 23 Clark Hill FL350+
label: 124.325
```

```videomap High sectors
file: videomaps/ZJX-stars.mappack
map: ZJX HIGH TEST
map: State Lines
width: 100%
extent: N035.40.00.000,W083.40.00.000 N029.40.00.000,W076.30.00.000

polygon: N030.11.59.075,W079.16.50.830 N029.49.36.098,W079.53.36.845 N030.34.42.240,W079.41.28.842 N030.34.42.290,W079.41.46.518 N031.59.56.404,W079.17.44.246 N031.21.07.304,W077.00.32.080 N030.00.00.000,W077.00.14.299 N030.00.00.000,W077.13.00.001
polygon: N031.59.56.404,W079.17.44.246 N032.30.58.514,W079.08.26.304 N033.50.15.349,W078.23.18.449 N033.50.15.349,W078.08.25.728 N033.58.06.661,W078.06.54.914 N032.57.27.936,W076.46.20.996 N032.15.16.204,W077.00.43.945 N031.21.07.304,W077.00.32.080
polygon: N034.48.53.287,W080.15.45.173 N034.51.03.758,W080.08.26.855 N034.51.40.381,W079.54.33.678 N034.43.22.872,W079.43.30.180 N032.46.58.148,W080.51.46.148 N032.24.04.234,W081.23.38.720 N032.23.04.567,W081.24.34.502 N032.40.50.776,W081.53.50.147 N032.37.59.120,W081.54.50.738 N032.53.24.396,W081.50.36.730 N033.53.45.366,W081.50.21.844 N034.11.41.255,W081.38.53.372 N034.17.36.996,W081.34.28.013 N034.25.33.611,W081.14.24.486 N034.42.11.002,W080.34.41.002
polygon: N032.23.39.116,W080.13.31.861 N032.46.58.148,W080.51.46.148 N034.43.22.872,W079.43.30.180 N034.26.10.428,W079.19.35.810 N034.27.48.575,W078.46.22.123 N033.58.06.661,W078.06.54.914 N033.50.15.349,W078.08.25.728 N033.50.15.349,W078.23.18.449 N032.30.58.514,W079.08.26.304 N031.59.56.404,W079.17.44.246
polygon: N031.03.59.054,W081.32.45.481 N031.16.30.151,W081.35.29.152 N031.27.56.128,W081.30.01.840 N032.01.40.483,W081.30.01.840 N032.23.04.567,W081.24.34.502 N032.24.04.234,W081.23.38.720 N032.47.03.116,W080.51.54.295 N032.23.39.116,W080.13.31.861 N031.59.56.404,W079.17.44.246 N030.34.42.290,W079.41.46.518 N030.34.58.253,W080.57.17.896 N030.33.41.389,W081.20.06.709 N030.49.09.152,W081.33.30.132
polygon: N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.56.370,W080.57.51.455 N030.34.42.240,W079.41.28.842 N029.49.36.098,W079.53.36.845 N029.48.34.214,W079.54.33.678 N029.48.29.606,W079.54.16.571 N029.36.00.000,W079.57.38.468 N029.36.00.000,W081.17.01.606
polygon: N029.56.00.542,W081.58.14.621 N030.11.53.570,W082.03.02.315 N030.27.48.899,W081.57.03.560 N030.49.09.134,W081.33.29.758 N030.33.41.389,W081.20.06.709 N030.17.52.051,W081.19.36.937 N029.36.00.000,W081.17.01.606 N029.36.00.000,W081.52.12.215
polygon: N031.41.20.857,W083.06.11.459 N031.41.02.022,W083.05.59.748 N032.09.26.852,W082.20.07.260 N032.33.45.000,W081.56.00.002 N032.40.50.776,W081.53.50.147 N032.23.04.567,W081.24.34.502 N032.01.40.483,W081.30.01.840 N031.27.56.128,W081.30.01.840 N031.16.30.151,W081.35.29.152 N031.03.59.054,W081.32.45.481 N030.49.08.983,W081.33.30.139 N030.27.48.899,W081.57.03.560 N030.11.53.596,W082.03.02.236 N030.21.27.166,W082.05.55.464 N030.44.43.753,W082.38.54.294 N030.56.13.553,W082.46.50.372 N031.40.52.525,W083.06.55.530
polygon: N033.53.20.000,W081.50.59.993 N032.53.29.998,W081.50.37.007 N032.37.59.120,W081.54.50.738 N032.33.14.922,W081.56.31.052 N032.10.00.005,W082.20.00.010 N031.54.50.000,W082.44.30.008 N032.44.00.002,W083.33.40.000 N032.46.46.251,W083.36.00.000 N033.35.07.281,W083.36.00.000 N033.47.52.994,W082.26.26.012
polygon: N034.26.00.002,W081.14.30.008 N034.17.46.882,W081.34.59.405 N034.11.41.255,W081.38.53.372 N033.59.07.004,W081.48.15.995 N033.53.20.000,W081.50.59.993 N033.47.52.994,W082.26.26.012 N033.35.07.281,W083.36.00.000 N034.10.16.833,W083.36.00.000 N034.32.49.999,W082.59.23.003 N035.04.59.995,W082.05.59.993 N035.14.00.002,W082.03.00.011 N035.21.30.002,W082.04.14.992 N035.36.00.000,W081.30.57.919 N035.36.00.000,W081.25.31.013 N035.17.59.996,W081.18.50.000 N035.06.52.002,W081.11.46.997
polygon: N035.23.00.006,W079.48.15.008 N035.06.59.994,W079.59.38.990 N034.51.20.002,W080.08.50.006 N034.45.09.461,W080.28.17.112 N034.26.00.002,W081.14.30.008 N035.06.52.002,W081.11.46.997 N035.17.59.996,W081.18.50.000 N035.36.00.000,W081.25.31.013 N035.36.00.000,W079.47.08.984
polygon: N032.12.01.004,W076.48.59.008 N032.25.28.783,W076.30.00.000 N029.36.00.000,W076.30.00.000 N029.36.00.000,W076.51.42.698 N030.00.00.000,W077.00.14.299 N031.20.53.869,W077.00.32.029 N031.20.54.042,W076.59.45.197 N031.21.07.304,W077.00.32.080 N032.14.51.425,W077.00.43.855
polygon: N029.40.00.000,W076.52.25.419 N029.40.00.000,W077.57.26.282 N030.04.12.198,W077.56.11.659 N029.59.59.642,W077.13.00.038 N029.59.55.677,W076.59.13.179
polygon: N030.04.12.198,W077.56.11.659 N029.40.00.000,W077.57.26.282 N029.40.00.000,W078.45.44.776 N030.08.31.517,W078.40.54.091
polygon: N029.49.35.792,W079.53.36.656 N030.11.59.811,W079.17.02.926 N030.08.31.517,W078.40.54.091 N029.40.00.000,W078.45.44.776 N029.40.00.000,W079.56.29.057 N029.49.23.794,W079.53.56.147
polygon: N034.29.54.712,W078.43.05.207 N034.24.06.282,W078.41.29.998 N034.26.39.995,W078.45.00.000 N034.25.29.996,W079.20.00.010 N034.50.59.993,W079.54.59.990 N034.51.20.002,W080.08.50.006 N035.06.30.002,W080.00.00.000 N035.23.00.006,W079.48.15.008 N035.40.00.000,W079.46.48.669 N035.40.00.000,W077.37.13.165
polygon: N035.40.00.000,W076.30.00.000 N033.10.18.310,W076.30.00.000 N032.49.04.105,W076.44.27.654 N032.52.04.868,W076.48.38.254 N032.58.03.997,W076.46.45.991 N033.50.30.001,W077.55.58.764 N033.50.31.006,W078.09.39.024 N033.59.53.952,W078.22.39.468 N034.09.30.424,W078.21.33.394 N034.24.06.282,W078.41.29.998 N034.29.54.712,W078.43.05.207 N035.40.00.000,W077.37.31.831
polygon: N031.40.52.525,W083.07.15.268 N030.55.53.519,W082.47.01.097 N030.27.26.453,W083.02.12.851 N030.24.26.852,W083.09.24.340 N030.22.05.187,W083.34.32.464 N030.29.21.539,W083.40.00.000 N031.40.52.525,W083.40.00.000
polygon: N030.55.55.709,W082.46.59.927 N030.44.30.016,W082.39.05.926 N030.21.16.033,W082.06.10.905 N029.40.00.000,W081.53.43.466 N029.40.00.000,W082.55.13.413 N030.24.11.946,W083.12.51.700 N030.24.26.852,W083.09.24.340 N030.27.26.453,W083.02.12.851
point: N030.57.48.080,W078.17.51.334
label: 35 Torry SFC-FL360
label: 134.850
point: N032.44.13.225,W077.55.52.893
label: 52 Metta SFC-FL360
label: 135.050
point: N033.23.24.922,W081.10.26.516
label: ZJX 66 Aiken FL240-FL340
label: 127.875
point: N033.18.39.233,W079.37.14.528
label: ZJX 47 Summer FL240-FL340
label: 124.075
point: N031.43.56.266,W080.26.08.431
label: ZJX 68 States FL240-FL340
label: 126.125
point: N030.03.44.075,W080.34.16.613
label: ZJX 58 St. Augustine SFC-FL340
label: 126.350
point: N030.14.52.823,W081.40.40.399
label: ZJX 75 Green Cove FL240-FL340
label: 127.475
point: N031.22.13.139,W082.15.38.730
label: ZJX 50 Alma FL240-FL340
label: 135.975
point: N033.14.18.639,W082.43.22.501
label: ZTL 20 Dublin FL240-FL340
point: N034.36.53.998,W082.03.13.264
label: ZTL 32 Spartanburg / 34 Georgia
point: N034.59.06.002,W080.38.17.409
label: ZTL 33 Charlotte FL240-FL340
point: N030.40.26.935,W076.45.11.582
label: ZWY 88 New York Oceanic (N88) 130.100
point: N029.49.58.578,W077.26.34.467
label: ZMA 19 Nucar SFC-UNL
label: 123.675
point: N029.52.26.970,W078.20.10.096
label: ZMA 18 Adoor SFC-UNL
label: 134.350
point: N029.54.38.951,W079.11.04.292
label: ZMA 17 Bgdog SFC-UNL
label: 128.650
point: N035.10.42.464,W079.01.23.785
label: ZDC 36 Raleigh FL240+
label: 118.925
point: N034.21.44.526,W077.31.38.459
label: ZDC 09 Dixon SFC-UNL
label: 118.825
point: N031.14.55.181,W083.18.08.192
label: ZJX 33 Geneva FL240-FL360
label: 125.050
point: N030.02.00.418,W082.32.04.263
label: ZJX 78 Lake City FL240-FL340
label: 133.875
```

## Low sectors and neighbors

The North lows (SOP v1.4 ch.1/7) and the neighbouring lows. 53 and 54 share one lateral area split at 9,500. Approach controls are on the next map.

```videomap Low sectors
file: videomaps/ZJX-stars.mappack
map: ZJX LOW TEST
map: State Lines
width: 100%
extent: N035.40.00.000,W083.40.00.000 N029.40.00.000,W076.30.00.000

polygon: N030.48.04.295,W081.42.08.093 N031.00.11.974,W081.46.50.768 N031.23.19.205,W082.00.14.198 N032.01.08.155,W081.59.44.578 N032.04.29.935,W081.09.39.006 N031.25.50.707,W079.27.22.270 N030.35.07.055,W079.41.52.080 N030.35.07.055,W080.57.44.867 N030.32.59.910,W081.20.23.330 N030.33.30.978,W081.20.26.239 N030.32.58.945,W081.20.33.655 N030.33.30.978,W081.21.40.615 N030.32.01.824,W081.57.10.246 N030.35.55.086,W081.54.46.861
polygon: N034.43.27.826,W080.30.28.235 N034.51.12.146,W080.09.08.712 N034.51.12.146,W079.55.45.282 N034.43.03.367,W079.44.50.633 N034.34.29.287,W079.11.07.174 N033.40.42.481,W079.40.52.561 N033.39.52.945,W080.21.02.851
polygon: N034.23.47.152,W081.19.46.416 N034.43.27.826,W080.30.28.235 N033.39.52.945,W080.21.02.851 N033.30.47.614,W080.30.28.235 N033.06.20.401,W080.44.21.437 N033.08.25.001,W080.53.17.048 N033.32.02.418,W081.50.48.872 N033.53.20.000,W081.50.59.993 N033.59.07.004,W081.48.15.995 N034.17.41.543,W081.34.17.184
polygon: N033.32.02.418,W081.50.48.872 N033.08.25.001,W080.53.17.048 N033.00.06.275,W080.18.34.070 N032.45.06.620,W080.02.12.109 N032.43.26.494,W079.45.20.380 N032.37.35.821,W079.32.56.468 N032.30.25.837,W079.08.54.269 N031.25.50.707,W079.27.22.270 N032.04.29.935,W081.09.39.006 N032.01.08.155,W081.59.44.578 N032.17.27.506,W082.11.23.734 N032.17.36.841,W082.11.50.406 N032.33.45.000,W081.56.00.002 N032.54.00.994,W081.50.29.015
polygon: N033.30.47.614,W080.30.28.235 N033.39.52.945,W080.21.02.851 N033.40.42.481,W079.40.52.561 N034.34.01.351,W079.11.22.632 N034.27.32.468,W078.44.20.314 N033.58.00.743,W078.06.38.804 N032.20.26.693,W078.35.24.702 N032.37.35.821,W079.32.56.468 N032.43.26.494,W079.45.20.380 N032.45.06.620,W080.02.12.109 N033.00.06.275,W080.18.34.070 N033.06.23.641,W080.44.19.597
polygon: N032.07.12.925,W083.32.20.810 N032.06.58.028,W083.30.00.166 N032.26.50.006,W082.38.45.010 N032.17.18.071,W082.12.08.366 N032.17.36.841,W082.11.50.406 N032.17.27.506,W082.11.23.734 N032.01.17.620,W081.59.44.455 N031.23.19.205,W082.00.14.198 N031.00.11.974,W081.46.50.768 N030.48.04.295,W081.42.08.093 N030.35.55.666,W081.54.46.256 N030.47.22.762,W082.37.55.708 N030.36.55.908,W082.37.55.708 N030.36.56.138,W083.35.37.946 N032.07.04.253,W083.33.39.953
polygon: N030.36.56.138,W083.35.37.946 N030.36.55.908,W082.37.55.708 N030.47.22.762,W082.37.55.708 N030.35.55.666,W081.54.46.256 N030.28.39.389,W081.59.14.680 N029.56.59.755,W081.58.30.050 N029.55.56.014,W081.58.12.612 N030.03.00.533,W082.17.05.932 N029.47.32.078,W082.40.09.602 N029.48.18.702,W082.53.59.485 N029.47.48.214,W083.05.53.239 N030.23.12.264,W083.33.39.618
polygon: N029.55.28.250,W081.58.04.696 N029.56.59.755,W081.58.30.050 N030.28.39.389,W081.59.14.680 N030.32.01.824,W081.57.10.246 N030.33.30.978,W081.21.40.615 N030.32.54.398,W081.20.24.155 N029.36.00.000,W081.17.09.496 N029.36.00.000,W081.52.31.492
polygon: N033.53.45.085,W081.52.15.884 N033.32.27.323,W081.50.52.098 N033.32.26.833,W081.51.48.334 N033.32.03.091,W081.50.50.510 N033.31.37.229,W081.50.48.653 N032.54.04.223,W081.50.33.958 N032.33.37.667,W081.56.31.013 N032.17.37.583,W082.11.52.526 N032.27.02.552,W082.38.46.655 N032.37.15.002,W082.40.06.996 N032.53.15.004,W082.39.44.993 N033.00.00.000,W082.41.59.989 N033.30.30.089,W082.54.29.916 N034.03.14.994,W082.20.59.993
polygon: N033.30.30.006,W082.54.29.999 N033.00.00.000,W082.41.59.989 N032.53.15.004,W082.39.44.993 N032.37.15.002,W082.40.06.996 N032.27.02.552,W082.38.46.655 N032.16.40.004,W083.05.59.993 N032.44.00.002,W083.33.00.011 N032.47.26.844,W083.36.00.000 N033.27.29.104,W083.36.00.000
polygon: N035.15.18.004,W081.43.15.985 N035.17.59.996,W081.18.50.000 N035.06.52.002,W081.11.46.997 N034.26.00.002,W081.14.30.008 N034.18.07.632,W081.33.57.085 N033.54.18.558,W081.52.18.080 N033.53.45.085,W081.52.15.884 N034.03.14.994,W082.20.59.993 N034.15.42.998,W082.27.21.989 N034.20.41.003,W082.27.18.994 N034.29.52.998,W082.22.27.005 N034.50.20.004,W082.23.40.009 N035.06.59.994,W082.26.29.998 N035.20.16.998,W082.37.00.008 N035.14.13.006,W082.11.26.012
polygon: N035.19.26.994,W080.57.33.991 N035.30.00.000,W080.13.44.990 N035.36.00.000,W079.55.55.010 N035.36.00.000,W079.47.14.064 N035.23.00.006,W079.48.15.008 N035.06.30.002,W080.00.00.000 N034.51.20.002,W080.08.50.006 N034.44.51.004,W080.28.07.993 N034.26.00.002,W081.14.30.008 N035.06.52.002,W081.11.46.997 N035.09.09.000,W081.13.12.994
polygon: N030.17.52.051,W081.19.36.937 N030.33.41.389,W081.20.06.709 N030.34.56.370,W080.57.51.455 N030.34.42.240,W079.41.28.842 N029.49.36.098,W079.53.36.845 N029.48.34.214,W079.54.33.678 N029.48.29.606,W079.54.16.571 N029.36.00.000,W079.57.38.468 N029.36.00.000,W081.17.01.606
polygon: N029.59.59.640,W077.13.00.001 N029.59.55.677,W076.59.13.179 N029.40.00.000,W076.52.25.419 N029.40.00.000,W077.57.26.282 N030.04.12.198,W077.56.11.659
polygon: N030.04.12.198,W077.56.11.659 N029.40.00.000,W077.57.26.282 N029.40.00.000,W078.45.44.776 N030.08.31.517,W078.40.54.091
polygon: N029.49.35.792,W079.53.36.656 N030.11.59.811,W079.17.02.926 N030.08.31.517,W078.40.54.091 N029.40.00.000,W078.45.44.776 N029.40.00.000,W079.56.29.057 N029.49.23.794,W079.53.56.147
polygon: N035.40.00.000,W079.46.48.668 N035.40.00.000,W076.30.00.000 N033.10.18.310,W076.30.00.000 N032.49.04.105,W076.44.27.654 N032.52.04.868,W076.48.38.254 N032.58.03.997,W076.46.45.991 N033.50.30.001,W077.55.58.764 N033.50.31.006,W078.09.39.024 N033.59.53.952,W078.22.39.468 N034.09.30.424,W078.21.33.394 N034.26.39.995,W078.45.00.000 N034.25.29.996,W079.20.00.010 N034.50.59.993,W079.54.59.990 N034.51.20.002,W080.08.50.006 N035.06.30.002,W080.00.00.000 N035.23.00.006,W079.48.15.008
polygon: N031.25.45.757,W079.27.04.964 N031.59.49.699,W079.17.20.548 N031.21.07.306,W077.00.32.079 N030.00.14.528,W077.00.24.916 N030.00.17.642,W077.12.59.106 N030.12.17.735,W079.17.04.580 N029.50.14.675,W079.53.07.827 N030.34.37.564,W079.41.11.460 N030.35.11.993,W079.41.31.948
polygon: N032.14.51.423,W077.00.43.855 N031.21.07.306,W077.00.32.079 N031.59.49.699,W079.17.20.548 N032.30.03.385,W079.08.41.967 N032.20.16.802,W078.35.09.663 N033.50.13.006,W078.08.37.937 N033.50.12.044,W077.56.24.402 N032.57.57.290,W076.47.06.947 N032.52.08.566,W076.48.55.870 N032.51.31.342,W076.48.22.543
point: N031.11.45.589,W080.42.28.135
label: 53 Brunswick SFC-090 / 54 Jekyll 100-FL230
label: 126.750 / 124.675
point: N034.07.20.201,W079.55.37.764
label: 71 Florence SFC-FL230
label: 133.450
point: N033.56.13.502,W081.06.33.084
label: 72 Columbia SFC-FL230
label: 124.700
point: N032.24.29.516,W080.37.51.803
label: 73 Allendale SFC-FL230
label: 132.925
point: N033.18.35.627,W079.27.50.003
label: 74 Charleston SFC-FL230
label: 134.375
point: N031.42.13.680,W082.47.05.785
label: ZJX 29 Waycross SFC-FL230
label: 127.575
point: N030.13.06.398,W082.42.18.530
label: ZJX 77 Taylor SFC-FL230
label: 125.375
point: N030.12.49.572,W081.39.03.916
label: ZJX 57 St. Johns SFC-FL230
label: 134.000
point: N033.15.15.025,W082.19.28.595
label: ZTL 24 Augusta SFC-FL230
label: 128.100
point: N032.56.37.502,W083.08.26.246
label: ZTL 19 Sinca SFC-FL230
label: 123.950
point: N034.40.06.501,W081.48.18.620
label: ZTL 31 Unarm 110-FL230
point: N034.58.55.002,W080.38.21.856
label: ZTL 30 Locas 130-FL230
point: N030.03.44.075,W080.34.16.613
label: ZJX 58 St. Augustine SFC-FL340
label: 126.350
point: N029.49.58.578,W077.26.34.467
label: ZMA 19 Nucar SFC-UNL
label: 123.675
point: N029.52.26.970,W078.20.10.096
label: ZMA 18 Adoor SFC-UNL
label: 134.350
point: N029.54.38.951,W079.11.04.292
label: ZMA 17 Bgdog SFC-UNL
label: 128.650
point: N034.23.53.805,W077.33.06.770
label: ZDC 09 Dixon
label: 118.825
point: N030.55.27.943,W078.17.58.484
label: 35 Torry SFC-FL360
label: 134.850
point: N032.36.10.907,W077.42.03.200
label: 52 Metta SFC-FL360
label: 135.050
```

## Approach controls

TRACON strata from the TRACON SOPs and SOP ch.3 (the low sectors map is drawn underneath). ZTL 31 Unarm and 30 Locas start at 11,000/13,000 over the AGS and CLT approach airspace; FAY and ILM are ZDC approaches with ZJX above.

```videomap Approach controls
file: videomaps/ZJX-stars.mappack
map: ZJX LOW TEST
map: State Lines
width: 100%
extent: N035.40.00.000,W083.40.00.000 N029.40.00.000,W076.30.00.000

polygon: N034.05.03.278,W080.52.06.928 N033.46.13.184,W080.51.39.298 N033.17.32.244,W080.37.27.966 N033.08.28.295,W080.53.39.570 N033.21.59.994,W081.27.25.009 N033.46.42.996,W081.38.40.999 N033.59.08.434,W081.48.16.272 N034.04.59.995,W081.53.29.987 N034.18.02.948,W081.49.59.434 N034.28.33.017,W081.22.14.426 N034.35.43.364,W080.50.37.831 N034.17.04.132,W080.45.30.377
polygon: N034.35.36.848,W080.50.36.042 N034.42.08.215,W080.34.43.997 N034.40.10.495,W080.30.03.571 N034.35.52.566,W080.22.53.317 N034.33.49.270,W080.17.09.143 N034.25.10.056,W080.05.04.103 N033.58.01.088,W080.02.23.647 N033.52.56.986,W079.54.55.213 N033.51.10.292,W079.50.48.815 N033.24.41.713,W079.58.28.430 N033.17.34.645,W080.37.29.312 N033.46.13.184,W080.51.39.298 N034.05.03.278,W080.52.06.928 N034.17.04.132,W080.45.30.377
polygon: N034.42.08.215,W080.34.43.997 N034.44.51.004,W080.28.07.993 N034.51.20.002,W080.08.50.006 N034.50.59.993,W079.54.59.990 N034.25.55.006,W079.20.00.010 N034.26.15.551,W079.04.01.150 N034.13.01.045,W079.04.01.150 N033.49.40.084,W079.34.56.273 N033.49.02.676,W079.41.25.271 N033.50.01.576,W079.48.09.486 N033.52.56.986,W079.54.55.213 N033.58.01.088,W080.02.23.647 N034.25.10.056,W080.05.04.103 N034.33.49.270,W080.17.09.143 N034.35.52.566,W080.22.53.317 N034.40.10.495,W080.30.03.571
polygon: N033.51.10.292,W079.50.48.815 N033.50.01.576,W079.48.09.486 N033.49.02.676,W079.41.25.271 N033.49.40.084,W079.34.56.273 N034.13.01.045,W079.04.01.150 N034.26.15.551,W079.04.01.150 N034.26.39.995,W078.45.00.000 N034.10.00.005,W078.21.29.988 N033.50.29.980,W078.23.44.992 N033.43.58.300,W078.33.05.285 N033.40.40.282,W078.32.45.344 N033.37.22.379,W078.33.07.016 N033.34.10.625,W078.34.09.556 N033.31.10.808,W078.35.51.040 N033.28.28.373,W078.38.08.315 N033.26.08.228,W078.40.57.148 N033.24.14.591,W078.44.12.458 N033.22.50.887,W078.47.48.311 N033.21.59.638,W078.51.38.228 N033.21.42.376,W078.55.35.256 N033.22.06.956,W079.00.05.137 N033.17.03.307,W079.04.18.095 N033.10.51.956,W079.05.41.618 N033.05.33.752,W079.10.58.850 N033.23.47.191,W079.35.00.751 N033.24.41.713,W079.58.28.430
polygon: N033.24.41.713,W079.58.28.430 N033.23.47.191,W079.35.00.751 N033.05.33.752,W079.10.58.850 N032.28.07.720,W079.41.18.298 N032.30.44.194,W080.15.02.527 N032.35.59.597,W080.28.00.797 N032.45.58.928,W080.30.33.534 N032.48.33.163,W080.29.59.287 N032.51.44.118,W080.28.00.797 N032.54.27.979,W080.57.13.118 N033.08.28.295,W080.53.39.570 N033.17.33.396,W080.37.25.907
polygon: N032.30.22.273,W080.10.33.060 N032.00.00.000,W080.28.59.549 N032.09.26.798,W080.38.00.791 N032.16.56.798,W080.40.05.236 N032.16.40.469,W080.49.00.379 N032.19.56.906,W080.55.59.621 N032.29.53.120,W081.01.33.272 N032.38.00.665,W081.01.23.934 N032.54.27.979,W080.57.13.118 N032.51.44.118,W080.28.00.797 N032.48.33.163,W080.29.59.287 N032.45.58.928,W080.30.33.534 N032.35.59.597,W080.28.00.797 N032.30.44.194,W080.15.02.527
polygon: N032.00.00.000,W080.28.59.549 N031.36.54.547,W080.40.59.563 N031.27.32.569,W080.47.54.492 N031.27.32.569,W081.26.02.612 N031.33.26.852,W081.26.02.612 N031.35.27.193,W081.28.01.459 N031.35.27.193,W081.47.53.610 N031.50.59.770,W082.00.00.000 N032.01.27.271,W082.00.00.000 N032.38.00.474,W081.27.44.237 N032.38.00.665,W081.01.23.934 N032.29.53.120,W081.01.33.272 N032.19.56.906,W080.55.59.621 N032.16.40.469,W080.49.00.379 N032.16.56.798,W080.40.05.236 N032.09.26.798,W080.38.00.791
polygon: N032.19.43.968,W081.43.55.895 N032.27.21.798,W081.49.59.761 N032.30.06.523,W081.49.59.761 N032.32.39.080,W081.48.10.861 N032.33.49.547,W081.45.29.113 N032.33.49.547,W081.43.04.202 N032.32.00.467,W081.33.13.828
polygon: N033.59.06.000,W081.48.14.400 N033.46.44.400,W081.38.42.000 N033.22.01.200,W081.27.25.200 N033.00.39.600,W081.30.14.400 N032.52.51.600,W081.52.30.000 N033.00.00.000,W082.42.00.000 N033.18.25.200,W082.54.00.000 N033.41.31.200,W082.43.19.200 N034.04.58.800,W081.53.31.200
polygon: N034.27.32.468,W078.44.20.314 N034.24.37.519,W078.40.37.002 N034.23.59.993,W078.41.00.002 N034.26.39.995,W078.45.00.000 N034.25.55.006,W079.20.00.010 N034.42.41.443,W079.43.24.341 N034.34.29.287,W079.11.07.174 N034.34.01.351,W079.11.22.632
polygon: N033.50.30.001,W078.23.45.010 N034.09.40.669,W078.21.32.220 N033.58.00.743,W078.06.38.804 N033.50.30.001,W078.08.51.691
polygon: N029.49.25.162,W081.34.00.023 N029.36.00.000,W081.32.28.016 N029.36.00.000,W082.10.05.111 N029.43.45.595,W082.14.01.579 N030.02.59.996,W082.16.59.999 N030.21.40.000,W082.19.09.995 N030.43.30.000,W082.22.59.992 N031.00.00.000,W082.11.00.002 N031.00.00.000,W081.36.04.993 N030.53.48.998,W081.19.19.002 N030.39.50.000,W081.13.00.001 N030.36.00.000,W080.57.40.007 N030.03.19.998,W081.01.45.001 N029.51.19.001,W081.01.42.996
polygon: N034.44.22.474,W080.27.57.640 N034.51.12.146,W080.09.08.712 N034.51.12.146,W080.08.52.746 N034.45.30.942,W080.10.51.766 N034.38.20.000,W080.27.09.986 N034.41.56.220,W080.34.17.749
point: N033.52.55.000,W081.17.38.809
label: CAE APP SFC-100
point: N034.01.32.183,W080.27.23.103
label: SSC
point: N034.19.05.551,W079.34.14.674
label: FLO APP SFC-100
point: N033.46.30.488,W079.10.43.400
label: MYR APP SFC-100
point: N033.00.00.866,W080.05.38.517
label: CHS APP SFC-100
point: N032.24.55.013,W080.36.19.110
label: NBC SFC-100 (73 when closed)
point: N032.05.27.035,W081.15.20.531
label: SAV APP SFC-100
point: N032.23.32.883,W081.43.47.079
label: SAV SFC-030
point: N033.28.19.200,W082.09.52.041
label: AGS SFC-100 (ZTL)
point: N034.30.46.910,W079.12.19.395
label: FAY SFC-100 (ZDC)
point: N034.03.50.706,W078.18.09.059
label: ILM SFC-100 (ZDC)
point: N030.18.12.497,W081.39.22.955
label: JAX APP SFC-150
point: N034.44.56.708,W080.19.16.389
label: CLT APP SFC-160
```

## Sector procedures

Each sector's general procedures and descent table, from SOP chapter 7 and the LOAs. Only the sectors you are working are shown. BDRY means the boundary with the named facility.

::: if tcp:51
### 51 Knemo (FL370+)

- Over 35 and 52. Turbojets landing CLT must be cleared via the PITRW transition of the STOCR STAR (coordinate with 47 to join beyond PITRW).
- You hand traffic leaving offshore yourself. San Juan and Caribbean traffic via HARON / JAINS: New York Oceanic N88. Southbound to Miami Center: R17 near the coast, R18 in the middle, R19 farthest out. Northbound to Washington: W09 for most traffic, W25 for the Y-route overflights.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CLT | PITRW.STOCR# | FL350 | Descend upon entering, HO 52 |
| RDU | GARIC / BDRY | FL350 | Descend upon entering, HO 52 |

::: endif tcp:51

::: if tcp:35
### 35 Torry (SFC-FL360)

- Works the Atlantic route (AR/Y-route) traffic offshore. HADWN hold is near AR3, G446, Y232 and Y234.
- You hand traffic leaving offshore yourself. San Juan and Caribbean traffic via HARON / JAINS: New York Oceanic N88. Southbound to Miami Center: R17 near the coast, R18 in the middle, R19 farthest out. Northbound to Washington: W09 for most traffic, W25 for the Y-route overflights.

::: endif tcp:35

::: if tcp:52
### 52 Metta (SFC-FL360)

- Same CLT PITRW/STOCR rule as 51.
- You hand traffic leaving offshore yourself. San Juan and Caribbean traffic via HARON / JAINS: New York Oceanic N88. Southbound to Miami Center: R17 near the coast, R18 in the middle, R19 farthest out. Northbound to Washington: W09 for most traffic, W25 for the Y-route overflights.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CLT | PITRW.STOCR# | PITRW AOB FL310 |  |
| RDU | GARIC / BDRY | FL290 at ZDC BDRY | Released for descent to FL240 20 NM from BDRY |

::: endif tcp:52

::: if tcp:71
### 71 Florence (SFC-FL230)

- Primary position of the area. Works CLT arrivals (flashed straight to Charlotte Approach before the CLT shelf) and the ZDC boundary.
- RDU arrivals: 66 crosses 20 NM south of JURDI/TENNI at FL240; 71 descends them to the ZDC BDRY.
- TRACON tops: FLO and MYR release departures at 10,000. CLT APP is SFC-16,000. You are flashed them right after takeoff.
- Runway (SOP calm wind): MYR 18.
- Altimeters: add KFLO KMYR with AR (e.g. AR KFLO); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| FLO MYR SSC | - | BDRY at 11,000 | APP BDRY |
| CLT | STOCR# | Descend via | Assign coordinated direction of arrival |
| CLT | MLLET# | MLLET at 12,000 (north ops) / 14,000 (south ops) |  |
| CLT | RASLN# | RASLN at 12,000 / 14,000, 250 kt | Turbojets, north / south ops |
| CLT | RASLN# | RASLN at 8,000 / 10,000, 250 kt | Turboprops, north / south ops |
| RDU | DMSTR# / BUZZY# | BDRY AOB FL210 (jets) / 17,000 (props) | ZDC BDRY |

::: endif tcp:71

::: if tcp:72
### 72 Columbia (SFC-FL230)

- AIT (ZTL LOA 6c): CLT departures via the ZJX climb shelf. ZTL 30 flashes you, you flash 66 Aiken right away, and ZTL switches the aircraft straight to 66. If 66 hasn't accepted by the ZTL / ZJX boundary, ZTL switches it to you.
- AIT (ZTL LOA 6e): CAE area arrivals from ZTL 24 / 31 low. ZTL flashes you, you flash CAE Approach right away, and ZTL switches the aircraft straight to CAE. If CAE hasn't accepted by the ZTL / ZJX low boundary, ZTL switches it to you. No altitude or split condition in the LOA.
- Aiken (66) has control for speed increase on CLT departures established on SIDs, and for turns direct MAVRC on the BEAVY SID.
- TRACON tops: CAE and SSC (Shaw) release departures at 10,000. CLT APP is SFC-16,000. You are flashed them right after takeoff.
- Runway (SOP calm wind): CAE 11.
- AGS (Augusta) and KDNL are ZTL's. Only the corner of AGS airspace east of about 81.85W lies under 72/73.
- Altimeters: add KCAE with AR (e.g. AR KCAE); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CAE SSC | - | BDRY at 11,000 | APP BDRY |
| CHS | OSPRI# | TRTLS at 11,000 |  |
| NBC | - | BDRY at 11,000 | 73 BDRY |
| AGS | STWRT# | STWRT at 11,000, 250 kt |  |

::: endif tcp:72

::: if tcp:73
### 73 Allendale (SFC-FL230)

- Works CHS and SAV TRACON arrivals. With 53/54: northbound ODD, southbound EVEN; V37 traffic likewise.
- TRACON tops: CHS and SAV release departures at 10,000. SAV also owns a small lobe SFC-3,000 to the northwest. You are flashed them right after takeoff.
- Runways (SOP calm wind): CHS north ops (arrive 33, depart 3), SAV 10.
- NBC (Beaufort) approach is closed: its airspace is yours. SAV APP keeps the sliver east of KHXD and works the HXD arrivals.
- You own KBNL.
- AGS (Augusta) and KDNL are ZTL's. Only the corner of AGS airspace east of about 81.85W lies under 72/73.
- Altimeters: add KSAV KCHS with AR (e.g. AR KSAV); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CAE | - | BDRY at 11,000 | CAE APP BDRY |
| CHS | BAGGY# | DREWE at 11,000 |  |
| SAV | LOTTS / PLZZZ / SOOOP | 11,000 |  |
| AGS | STUGE# | STUGE AOB 12,000, 250 kt |  |

::: endif tcp:73

::: if tcp:74
### 74 Charleston (SFC-FL230)

- Works CHS and MYR TRACON arrivals. Summer clears KSAV/KSVN landers CHS..LGRHD..SOOOP, crossing 20 NM out of CHS at FL240, and hands them to 74 for further descent.
- TRACON tops: CHS and MYR release departures at 10,000. You are flashed them right after takeoff.
- Runways (SOP calm wind): CHS north ops (arrive 33, depart 3), MYR 18.
- Altimeters: add KCHS KMYR with AR (e.g. AR KCHS); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| CAE FLO MYR SSC | - | BDRY at 11,000 | APP BDRY |
| CHS | AMYLU# | CRAAW at 11,000 |  |
| FAY ILM | - | BDRY at 11,000 | ZDC APP BDRY |

::: endif tcp:74

::: if tcp:54
### 54 Jekyll (100-FL230)

- Works JAX and SAV TRACON arrivals.
- Northbound ODD / southbound EVEN with Allendale, with Baxley/Waycross west of V267, and with St Johns/St Augustine.
- TRACON tops: SAV releases departures at 10,000. JAX APP is SFC-15,000. You are flashed them right after takeoff.
- Runway (SOP calm wind): SAV 10.
- 53 and 54 share one lateral area split at 9,500: 53 SFC-9,000, 54 10,000-FL230. KSSI and KBQK departures come to you from 53 on the climb; their arrivals go back to 53 below 9,500.
- Altimeters: add KSAV with AR (e.g. AR KSAV); vice does not preset the ALTIM SET list.

| Destination | STAR / route | Restriction | Notes |
|---|---|---|---|
| JAX | HOTAR# | BDRY AOB 16,000 | JAX APP has control for descent to 10,000 |
| VQQ NIP SGJ HEG | - | BDRY AOB 10,000 |  |
| CRG NRB | - | JAX APP BDRY |  |
| JAX | LUNNI# | LUNNI at 8,000 (west ops) / 10,000 (east ops) |  |
| SAV | - | BDRY at 10,000 | SAV APP BDRY |

::: endif tcp:54

::: if tcp:53
### 53 Brunswick (SFC-090)

- Works SSI traffic; usually opened off Jekyll.
- With Baxley/Waycross west of V267: northbound ODD, southbound EVEN.
- 53 and 54 share one lateral area split at 9,500: 53 SFC-9,000, 54 10,000-FL230. You own KSSI and KBQK (untowered: release their departures from Launch Control). Their departures go to 54 on the climb; arrivals come back to you below 9,500.
- Altimeters: add KSAV with AR (e.g. AR KSAV); vice does not preset the ALTIM SET list.

::: endif tcp:53

## LOA restrictions into North

- ZDC southbound: CHS via AMYLU AOB FL280; SAV via Q409 AOB FL340; CAE/SSC AOB FL220; CLT (OKNEE/TORQD, MLLET) and FLO (RASLN) AOB FL220; MYR 11,000 at the BDRY east of SMPRR, AOB FL190 west of it.
- ZTL: CHS AOB FL270/FL280; SAV LOTTS 11,000; CAE 55 NM out at 17,000 to 74.

## Altitude rules

- West of Q77/V267: northbound EVEN, southbound ODD. East of Q77/V267: northbound ODD, southbound EVEN.
- Elsewhere the computer-run sectors keep cruise levels correct for direction of flight.

::: endif KFLO
::: endif tcp:35,tcp:51,tcp:52,tcp:53,tcp:54,tcp:71,tcp:72,tcp:73,tcp:74

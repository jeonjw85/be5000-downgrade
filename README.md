# be5000-downgrade

**한국어** · [English](README.en.md)

Xiaomi BE5000(RD18) 재고 펌웨어를 macOS에서 1.0.91 → 1.0.53으로 다운그레이드하는 Go CLI 도구

원하면 [xmir-patcher](https://github.com/openwrt-xiaomi/xmir-patcher)를 이어서 실행해 root/영구 SSH까지 설치 가능

다운그레이드부터 xmir-patcher 연동, OpenWrt 설치까지 전체 순서는 [docs/GUIDE.md](docs/GUIDE.md) 참고

> [!CAUTION]
> **다운그레이드 전원 차단 타이밍을 놓치면 라우터가 벽돌이 됨, 본인 소유 BE5000에서만 사용**
>
> - 재고 부트로더의 다운그레이드 거부를 우회하려고 펌웨어 기록 중 일부러 전원을 차단함
> - 벽돌 시 UART 복구 필요: [xiaomi-be5000-openwrt UART 복구 안내](https://github.com/pabragin/xiaomi-be5000-openwrt)
> - 설정이나 데이터 초기화 가능
> - 확인한 조합은 BE5000 재고 1.0.91 → 1.0.53 하나뿐, 다른 버전이나 모델은 보장 안 함
> - 저장소에 Xiaomi 펌웨어 바이너리는 없음, 펌웨어는 Xiaomi 공식 서버에서 받음

## 동작 원리

BE5000은 A/B 듀얼 파티션(`rootfs`, `rootfs_slave`) 구조라서 재고 부트로더가 현재보다 낮은 버전 설치는 거부함

이 도구는 그 버전 비교를 깨뜨림

1. 1차: 1.0.91을 TFTP로 보내 비활성 rootfs를 쓰다가 전송 완료 12초 뒤 전원을 뽑게 함, 한쪽 rootfs 버전 정보가 깨짐
2. 2차: 같은 방법으로 1.0.91을 보내고 5초 뒤 전원 차단, 반대쪽 rootfs 버전 정보도 깨짐
3. 3차: 이제 1.0.53 설치가 통과됨, 1.0.53을 보낸 뒤에는 아직 전원 분리 금지, 플래싱이 끝나고 재부팅을 기다리는 시점에 파란불이 깜빡임, 보통 2분쯤 걸림
4. 파란불이 깜빡이면 전원 플러그를 뽑았다가 다시 연결해 재부팅하고 Enter, 재부팅이 끝나 `192.168.31.1`이 응답하면 다운그레이드 끝

재고 부트로더 TFTP 복구 모드 동작

- 컴퓨터를 `192.168.31.100/24`로 맞추고 DHCP(`192.168.31.2` 고정, bootfile `C0A81F02.img`, TFTP 서버 `192.168.31.100`)와 TFTP 서버를 띄움
- 라우터 전원을 분리한 상태에서 Reset 버튼을 누른 채 전원을 연결, LED가 주황색으로 깜빡이면 Reset에서 손을 뗌
- 부트로더가 `C0A81F01`~`C0A81F05` 형태의 파일명으로 펌웨어를 요청, 서버는 파일명과 상관없이 현재 단계 펌웨어를 보냄

### 단계 요약

| 단계 | 보내는 펌웨어 | 완료 후 동작 |
|---|---|---|
| 1차 | 1.0.91 | 12초 카운트다운 후 전원 차단 안내, 전원 뽑은 상태에서 Enter 누르면 2차 안내 |
| 2차 | 1.0.91 | 5초 카운트다운 후 전원 차단 안내, 전원 뽑은 상태에서 Enter 누르면 3차 안내 |
| 3차 | 1.0.53 | 플래싱 중 전원 유지, 파란불 깜빡이면 전원 재연결하고 Enter, 이후 `192.168.31.1` 응답 대기 |
| 4차 (선택) | 없음 | Enter 누른 뒤 xmir-patcher `connect.py`, `install_ssh.py`, SSH 확인 |

## 요구사항

- macOS (Apple Silicon, Intel)
- USB 이더넷 어댑터 또는 내장 이더넷, 라우터 LAN 포트와 유선 연결
- 릴리스 바이너리 또는 Go 1.27 이상(소스 빌드 시)
- `--dhcp dnsmasq` 사용 시 `brew install dnsmasq`
- `--with-xmir` 또는 `--stage xmir` 사용 시 Python 3.8 이상과 [xmir-patcher](https://github.com/openwrt-xiaomi/xmir-patcher) 클론

## 설치와 빌드

```sh
git clone https://github.com/jeonjw85/be5000-downgrade && cd be5000-downgrade
make build            # bin/be5000-downgrade
make test             # 단위 테스트
make vet              # go vet
```

`go install github.com/jeonjw85/be5000-downgrade/cmd/be5000-downgrade@latest` 또는 GitHub Releases의 `be5000-downgrade-darwin-arm64`, `be5000-downgrade-darwin-amd64` 바이너리 사용

## 사용법

```sh
# 1. 환경 점검 (네트워크 변경, 플래싱 없음)
sudo ./bin/be5000-downgrade doctor

# 2. 기본 3단계 다운그레이드 (내장 DHCP)
sudo ./bin/be5000-downgrade

# 이전 스크립트와 같은 dnsmasq 조합
sudo ./bin/be5000-downgrade --dhcp dnsmasq

# 3차 뒤 xmir-patcher까지 실행
sudo ./bin/be5000-downgrade --with-xmir --xmir-dir ../xmir-patcher

# 이미 1.0.53인 상태에서 xmir 연동만 실행
sudo ./bin/be5000-downgrade --stage xmir --xmir-dir ../xmir-patcher
```

실행 시 동작

1. root 권한, macOS, 펌웨어(다운로드와 SHA-256 검증)를 확인하고 네트워크 인터페이스와 macOS 서비스 이름을 찾음
2. Mac을 `192.168.31.100/24`로 설정하고 DHCP와 TFTP 서버를 띄움, 다른 인터페이스에 `192.168.31.x` 주소가 있으면 경고
3. 단계마다 복구 모드 진입 안내, 전송 진행률, 전원 차단 카운트다운을 보여줌, 단계 사이에는 Enter 입력 필요, 1·2차는 전원 뽑은 상태에서 Enter 누르면 다음 단계의 Reset+전원 재연결 안내가 나옴, 3차는 파란불 확인 후 전원 재연결하고 Enter, 4차는 xmir 시작 전 Enter
4. Ctrl+C 누르거나 오류 나면 DHCP/TFTP 멈추고 네트워크 설정을 원래대로 돌림, 자동으로 못 돌리면 직접 실행할 명령을 출력

### 플래그

| 플래그 | 기본값 | 설명 |
|---|---|---|
| `--stage all\|1\|2\|3\|xmir` | `all` | 실행할 단계, `all`은 1~3차, `--with-xmir` 주면 4차까지 |
| `--with-xmir` | `false` | 3차 끝난 뒤 xmir-patcher 연동 실행 |
| `--xmir-dir PATH` | 자동 탐색 | xmir-patcher 디렉터리, `--xmir-dir`, `./xmir-patcher`, `../xmir-patcher` 순서 |
| `--break-fw PATH` | 자동 다운로드 | 1.0.91 펌웨어 로컬 파일, 알려진 SHA-256과 맞아야 함 |
| `--target-fw PATH` | 자동 다운로드 | 1.0.53 펌웨어 로컬 파일, 알려진 SHA-256과 맞아야 함 |
| `--iface NAME` | 자동 감지 | 네트워크 인터페이스 (예: `en5`) |
| `--service NAME` | 자동 감지 | macOS 네트워크 서비스 이름 (예: `AX88179B`, `USB 10/100/1000 LAN`) |
| `--dhcp builtin\|dnsmasq` | `builtin` | DHCP 백엔드, `dnsmasq`는 `brew install dnsmasq` 필요 |
| `--lang auto\|ko\|en` | `auto` | 출력 언어, `auto`는 시스템 로케일 따름 |
| `--cut1 DURATION` | `12s` | 1차 전송 완료 후 전원 차단 알림 시점 |
| `--cut2 DURATION` | `5s` | 2차 전송 완료 후 전원 차단 알림 시점 |
| `--ready-timeout DURATION` | `8m` | 3차 후 `192.168.31.1` 응답 대기 시간, 넘으면 경고하고 계속 기다림 |
| `--version` | | 버전 출력 |
| `--help` | | 도움말 출력 |

### 단계별 실행

```sh
sudo ./bin/be5000-downgrade --stage 1   # 1.0.91 전송, 12초 뒤 전원 차단 안내, Enter로 종료
sudo ./bin/be5000-downgrade --stage 2   # 1.0.91 전송, 5초 뒤 전원 차단 안내, Enter로 종료
sudo ./bin/be5000-downgrade --stage 3   # 1.0.53 전송, 파란불 확인 후 전원 재연결과 Enter, 응답 대기, 네트워크 원복
```

1·2차만 단독 실행하면 전원 차단 경고 뒤 "전원을 뽑은 뒤 Enter를 누르면 네트워크를 원복하고 종료합니다"가 나옴, 3차만 단독 실행하면 파란불 깜빡인 뒤 전원 재연결하고 Enter 눌러야 응답을 기다리기 시작함, 그 전에는 안 끝남

## xmir-patcher 연동

xmir-patcher 소스는 이 저장소에 없음, 미리 받아 둠

```sh
git clone https://github.com/openwrt-xiaomi/xmir-patcher
```

`--with-xmir`나 `--stage xmir` 사용 시 진행 방식

1. xmir-patcher 디렉터리를 찾고 `connect.py`, `install_ssh.py`, `requirements.txt` 있는지 확인, 없으면 clone 명령 보여주고 중단
2. `venv/bin/python` 없으면 `python3 -m venv venv`와 `pip install -r requirements.txt`로 venv 생성
3. `connect.py` 실행, 터미널에서 재고 공유기 웹 관리자 비밀번호 입력 필요, 첫 부팅 후 초기 설정이 필요하면 브라우저에서 `http://192.168.31.1` 설정을 먼저 끝냄
4. 성공하면 `install_ssh.py` 실행하고 `192.168.31.1:22`에서 SSH 배너 확인

xmir 단계 실패해도 다운그레이드(1~3차)는 이미 끝난 상태, 도구는 그 사실과 오류를 출력하고 네트워크 원복, root 비밀번호 등 xmir-patcher가 바꾸는 설정은 upstream 동작을 따름, 설치 후 비밀번호 바꾸는 게 좋음

## 펌웨어 출처와 검증

펌웨어는 Xiaomi 공식 서버에서 자동으로 받음, 캐시는 `~/Library/Caches/be5000-downgrade`에 저장되고 `sudo`로 실행하면 실제 사용자(`SUDO_USER`) 홈 기준

| 버전 | 파일명 | 크기 | SHA-256 | 공식 다운로드 |
|---|---|---|---|---|
| 1.0.91 | `miwifi_rd18_firmware_05f43_1.0.91.bin` | 30,152,712 | `27968aaa3efa56e7a90a6ef7da7a51f392f612d49b1948d5de20a9304f3e417b` | [bigota](https://bigota.miwifi.com/xiaoqiang/rom/rd18/miwifi_rd18_firmware_05f43_1.0.91.bin) · [cdn](https://cdn.cnbj1.fds.api.mi-img.com/xiaoqiang/rom/rd18/miwifi_rd18_firmware_05f43_1.0.91.bin) |
| 1.0.53 | `miwifi_rd18_firmware_6c571_1.0.53.bin` | 31,069,192 | `cdc567abd5b9d4ff10adb02ee9592575640e5607135a4588f05e7bdc2cab17d0` | [bigota](https://bigota.miwifi.com/xiaoqiang/rom/rd18/miwifi_rd18_firmware_6c571_1.0.53.bin) · [cdn](https://cdn.cnbj1.fds.api.mi-img.com/xiaoqiang/rom/rd18/miwifi_rd18_firmware_6c571_1.0.53.bin) |

다운로드 안 되면 위 링크에서 직접 받아 `--break-fw`나 `--target-fw`로 지정, 로컬 파일도 위 SHA-256과 맞아야 함

## 트러블슈팅

- 인터페이스 감지 실패 또는 후보 여러 개: `--iface en5 --service "USB 10/100/1000 LAN"`처럼 지정, 이름은 `networksetup -listallhardwareports`로 확인
- Wi-Fi 충돌 경고: Wi-Fi(`en0`)에 `192.168.31.x` 주소 있으면 Wi-Fi 끄거나 주소 변경
- UDP 67/69 사용 중: `sudo lsof -nP -iUDP:67 -iUDP:69`로 점유 프로세스 찾아 종료
- 3차 후 응답 없음: 전송 직후에는 전원 분리하지 말고 파란불 깜빡일 때까지 대기(약 2분), 파란불 깜빡이면 전원 플러그 뽑았다가 다시 연결하고 Enter, 재연결 전에는 `192.168.31.1` 연결 안 되는 게 정상이고 Enter 누른 뒤에만 응답 확인, 타임아웃 경고 떠도 계속 기다림, 중단은 Ctrl+C로만
- 네트워크 원복 실패: 출력되는 `networksetup -setdhcp <서비스>` 또는 `networksetup -setmanual <서비스> <IP> <마스크> <라우터>` 명령 직접 실행
- xmir 오류: 다운그레이드는 이미 끝남, `python3 --version`, xmir-patcher 디렉터리, 웹 초기 설정과 비밀번호 확인한 뒤 `--stage xmir`로 다시 실행
- 벽돌로 보임: 전원 차단 타이밍이 어긋났을 수 있음, UART 복구 안내([pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt)) 참고

## 실기기 검증 상태

이 Go 구현은 아직 실기기에서 전체 흐름을 확인하지 않음, 단위 테스트(`go test ./...`)만 통과한 상태

- [ ] 1.0.91 재고 BE5000에서 `--dhcp dnsmasq`로 1~3차 전체 성공, 재부팅 후 1.0.53 확인 (기존 스크립트로 확인한 흐름과 같은 구성)
- [ ] `--dhcp builtin`으로 1~3차 성공 (실기기 검증 필요)
- [ ] `--with-xmir`로 `connect.py`, `install_ssh.py` 완료 및 SSH 접속 확인
- [ ] `--stage` 단독 실행과 `doctor` 동작 확인
- [ ] Ctrl+C 시 네트워크 원복 확인

확인 전에는 기존 `run-tftp.sh`와 `dnsmasq` 조합으로 검증한 `--dhcp dnsmasq` 경로를 먼저 쓰는 게 좋음

## 크레딧

- [pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt): BE5000 OpenWrt 설치와 복구 문서, 재고 복귀 배경
- [openwrt-xiaomi/xmir-patcher](https://github.com/openwrt-xiaomi/xmir-patcher): xmir-patcher (선택 연동 대상)
- 펌웨어와 상표는 Xiaomi 소유, 이 저장소는 Xiaomi와 무관

## 라이선스

[MIT License](LICENSE)

# BE5000 진행 가이드: 다운그레이드, xmir-patcher, OpenWrt

Xiaomi BE5000(RD18) 재고 펌웨어에서 시작해 1.0.91에서 1.0.53으로 다운그레이드, xmir-patcher로 root/영구 SSH 설치, OpenWrt 설치까지의 순서

> [!WARNING]
> - 세 단계 모두 잘못되면 라우터가 벽돌 될 수 있음, 다운그레이드 전원 차단 타이밍과 OpenWrt 설치 중 전원 분리가 특히 위험함
> - 모든 작업은 본인 소유 기기에서만 함
> - 단계마다 결과 확인한 뒤 다음으로 넘어감
> - OpenWrt 올리기 전에 백업 남김, OpenWrt 설치 후 재고로 돌아가려면 백업과 UART 복구가 필요함
> - xmir-patcher는 재고 펌웨어(1.0.53)용임, OpenWrt 올린 뒤에는 다시 실행하지 않음

전체 흐름

```text
[재고 1.0.91]
   │  be5000-downgrade (1~3차, 전원 차단 타이밍 + Enter 게이트)
   ▼
[재고 1.0.53 · 192.168.31.1]
   │  xmir-patcher (connect.py → install_ssh.py) 또는 --stage xmir
   ▼
[재고 1.0.53 + root SSH · 22번 포트]
   │  pabragin/xiaomi-be5000-openwrt install.sh + 웹 업로드
   ▼
[OpenWrt · 192.168.1.1]
```

## 0. 준비물과 공통 주의사항

- macOS 컴퓨터와 USB 이더넷 어댑터 또는 내장 이더넷, 라우터 LAN 포트(1G 포트)와 유선 연결
- Wi-Fi가 `192.168.31.x` 대역에 동시에 잡혀 있으면 끄거나 주소 바꿈
- Go 1.27 이상(직접 빌드할 때) 또는 [Releases](https://github.com/jeonjw85/be5000-downgrade/releases) 바이너리
- 2단계에 쓸 [xmir-patcher](https://github.com/openwrt-xiaomi/xmir-patcher) 클론
- 3단계에 쓸 [pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt) 클론
- 단계 사이에 전원 뽑았다가 다시 연결해야 하므로 라우터 가까이에서 작업

아래 명령은 프로젝트 폴더(`be5000-downgrade/`)에서 실행한다고 가정함

```sh
cd be5000-downgrade
make build          # bin/be5000-downgrade 생성
sudo ./bin/be5000-downgrade doctor
```

## 1단계. 재고 펌웨어 1.0.91 → 1.0.53 다운그레이드

이미 재고 1.0.53이면 이 단계는 건너뛰고 2단계로, 재고 1.0.53에서 xmir-patcher 웹 취약점이 동작

### 1-1. 실행

```sh
# 내장 DHCP 사용 (기본)
sudo ./bin/be5000-downgrade --lang ko

# 기존 스크립트와 같은 dnsmasq 조합
sudo ./bin/be5000-downgrade --lang ko --dhcp dnsmasq

# 3차 뒤 xmir-patcher까지 이어서 실행 (2단계 대체)
sudo ./bin/be5000-downgrade --lang ko --with-xmir --xmir-dir ../xmir-patcher
```

### 1-2. 진행 순서 (단계마다 Enter로 구분)

1. 1차: 1.0.91을 TFTP로 보낸 뒤 12초 카운트다운 끝나면 `지금 전원을 뽑으세요` 경고 나옴
   - 전원 뽑음, 라우터는 꺼진 상태로 둔 채 Enter 누름
   - 다음 단계 안내 나오면 Reset 버튼 누른 채 전원 연결, 주황색으로 깜빡이면 Reset에서 손 뗌
2. 2차: 다시 1.0.91 보내고 5초 카운트다운 뒤 전원 차단 경고 나옴
   - 전원 뽑고 Enter 누름
   - 안내에 따라 Reset 누른 채 전원 다시 연결, 주황색으로 깜빡이면 Reset에서 손 뗌
3. 3차: 1.0.53 보냄, 아직 전원 뽑으면 안 됨
   - 파란불 깜빡일 때까지(약 2분) 기다림, 이때가 플래싱 끝나고 재부팅 기다리는 시점임
   - 파란불 깜빡이면 전원 플러그 뽑았다가 다시 연결해 재부팅하고 Enter 누름
   - `192.168.31.1` 응답하면 다운그레이드 끝

### 1-3. 완료 확인

```sh
ping 192.168.31.1
curl -I http://192.168.31.1/
```

- 브라우저에서 `http://192.168.31.1` 접속해 재고 펌웨어 1.0.53인지 확인
- 첫 부팅이면 웹 초기 설정(관리자 비밀번호 등) 끝내 둠, 2단계에서 이 비밀번호 씀
- 1·2차 전원 차단 타이밍 놓치거나 3차에서 너무 일찍 전원 뽑으면 벽돌 위험 있음, 잘못되면 UART 복구 안내([pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt)) 참고

## 2단계. xmir-patcher로 root와 영구 SSH

xmir-patcher는 재고 1.0.53 웹 인터페이스로 임시 root를 얻고, 커널 모듈로 `bdata`를 패치해 재부팅 후에도 남는 SSH를 설치하는 도구

### 2-1. xmir-patcher 준비

```sh
git clone https://github.com/openwrt-xiaomi/xmir-patcher
```

### 방법 A: 이 프로젝트 자동 연동 사용 (권장)

```sh
# 이미 1.0.53인 상태에서 xmir 연동만 실행
sudo ./bin/be5000-downgrade --lang ko --stage xmir --xmir-dir ../xmir-patcher
```

1단계부터 한 번에 하려면

```sh
sudo ./bin/be5000-downgrade --lang ko --with-xmir --xmir-dir ../xmir-patcher
```

자동으로 하는 일

1. xmir-patcher 디렉터리와 `connect.py`, `install_ssh.py`, `requirements.txt` 있는지 확인
2. `venv/bin/python` 없으면 `venv` 만들고 `requirements.txt` 설치, Python 3.8 이상 필요
3. `http://192.168.31.1` 응답 기다리고 웹 초기 설정 안내 출력한 뒤 Enter 받음
4. `connect.py` 실행, 터미널에서 재고 공유기 웹 관리자 비밀번호 입력
5. `install_ssh.py` 실행하고 `192.168.31.1:22`에서 SSH 배너 확인
6. 실패하면 직접 실행할 명령 출력하고 네트워크 원복

### 방법 B: xmir-patcher 직접 메뉴로 실행

```sh
cd xmir-patcher
./run.sh
```

메뉴에서 순서대로 실행

- `2 - Connect to device (install exploit)`: 웹 관리자 비밀번호 입력해 임시 root와 SSH 얻음
- `3 - Read full device info` (선택): 기기 정보 확인
- `4 - Create full backup` (권장): 재고 복구용 백업 보관
- `6 - Install permanent SSH`: 영구 SSH 설치

`run.sh` 처음 실행하면 Python venv와 의존성(`ssh2-python` 등) 준비함, macOS와 Linux에서는 Python 3.8 이상과 OpenSSL 필요

### 2-2. 완료 확인

```sh
ssh root@192.168.31.1
```

- SSH 접속되고 비밀번호 인증 되면 성공
- xmir-patcher가 정하는 root 비밀번호는 upstream 동작 따름, 접속한 뒤 비밀번호 바꾸는 게 좋음
- `outdir/`, `full_info.txt` 같은 백업 파일에는 MAC, 시리얼, 캘리브레이션 같은 기기 정보 들어 있음, 공개 저장소에 올리지 않음

## 3단계. OpenWrt 설치 (pabragin/xiaomi-be5000-openwrt)

OpenWrt는 [pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt) 설치 스크립트 사용, 2단계에서 root SSH가 되는 상태여야 함

### 3-1. 저장소 받기

```sh
git clone https://github.com/pabragin/xiaomi-be5000-openwrt
cd xiaomi-be5000-openwrt
```

### 3-2. 컴퓨터에서 설치 스크립트 실행

재고 라우터 주소는 보통 `192.168.31.1`임

```sh
sh install.sh root@192.168.31.1
```

스크립트가 하는 일

1. 라우터 접속 비밀번호 한 번 물음
2. 플래시 칩과 파티션 확인, 지원하지 않는 칩이면 쓰기 전에 멈춤
3. 전체 플래시 백업을 `be5000-backup-<날짜>` 폴더에 저장, 지우지 말고 보관
4. `YES` 입력하면 Wi-Fi 캘리브레이션 옮기고 부트로더 기록
5. 최신 릴리스 OpenWrt 이미지(plain, VPN 포함 `full`) 내려받아 체크섬 검증하고 경로 알려줌
6. 라우터 재부팅

참고

- 이미지 다운로드 실패하거나 오프라인이면 pabragin 저장소 README의 "If the image does not download" 절차대로 이미지와 `SHA256SUMS`를 `firmware/openwrt/`에 직접 넣고 다시 실행
- `be5000-backup-*` 폴더에는 기기별 MAC, 시리얼, 캘리브레이션 들어 있음, 공개하지 않음

### 3-3. 브라우저에서 OpenWrt 이미지 업로드

1. 컴퓨터 네트워크 주소 수동으로 맞춤
   - IP: `192.168.1.10`
   - 서브넷 마스크: `255.255.255.0`
   - macOS: 시스템 설정 → 네트워크 → 어댑터 → 세부사항 → TCP/IP → IPv4 수동
2. 브라우저에서 `http://192.168.1.1` 접속, 부트로더 웹 failsafe 화면임
3. 스크립트가 알려준 이미지 중 하나 고름
   - `openwrt-airoha-an7563-xiaomi_be5000-squashfs-sysupgrade.bin`: 기본(plain)
   - `openwrt-airoha-an7563-xiaomi_be5000-full-squashfs-sysupgrade.bin`: VPN 포함
4. Upload 누르고 Proceed 누름
5. 약 5분 동안 전원 분리하지 말고 기다림, 라우터가 OpenWrt로 재부팅됨

### 3-4. OpenWrt 초기 설정

1. 컴퓨터 네트워크 DHCP 자동으로 되돌림
2. 브라우저에서 `http://192.168.1.1` 접속해 관리자 비밀번호 정함, `https://`도 됨, 인증서는 자가 서명임
3. Network → Wireless에서 국가, SSID, 비밀번호 정하고 두 라디오 모두 Enable, Wi-Fi는 기본으로 꺼져 있음
4. 포트는 2.5G 포트(`eth1`)가 WAN(DHCP 클라이언트), 1G 포트 3개가 LAN임
5. 액세스 포인트로 쓸 때는 Network → Interfaces에서 `wan`, `wan6` 지우고 `eth1`을 `br-lan` 브리지 포트에 넣음, `eth1`을 브리지와 `wan`에 동시에 두면 LAN이 상위 네트워크와 합쳐질 수 있음

### 3-5. 이후 업그레이드

OpenWrt 올린 뒤에는 이 도구나 xmir-patcher가 아니라 OpenWrt의 `sysupgrade`나 LuCI 업그레이드 사용

## 4. 단계별 체크리스트

- [ ] `doctor`에서 macOS, root, 인터페이스, 펌웨어 항목 확인
- [ ] 1차 12초 전원 차단 후 재연결했을 때 주황색 LED 확인
- [ ] 2차 5초 전원 차단 후 재연결했을 때 주황색 LED 확인
- [ ] 3차 전송 후 파란불 깜빡일 때까지 전원 유지, 파란불 확인 후 전원 재연결과 Enter, `192.168.31.1` 응답 확인
- [ ] 재고 펌웨어 1.0.53과 웹 관리자 비밀번호 설정 확인
- [ ] xmir-patcher `connect.py` 성공, `install_ssh.py`로 영구 SSH 설치
- [ ] `ssh root@192.168.31.1` 접속 확인
- [ ] `install.sh` 백업 폴더(`be5000-backup-*`) 보관 확인
- [ ] `192.168.1.1` 웹 failsafe에서 이미지 업로드 완료, 5분 대기
- [ ] OpenWrt `http://192.168.1.1` 접속, 비밀번호와 Wi-Fi 설정 완료

## 5. 문제 해결

| 증상 | 확인할 것 |
|---|---|
| 1단계에서 `192.168.31.1` 응답 없음 | 3차는 파란불 깜빡인 뒤 전원 뽑았다가 다시 연결해야 응답함, 전원 유지하는 동안에는 응답 안 하는 게 정상 |
| Wi-Fi 충돌 경고 | Wi-Fi 끄거나 `192.168.31.x` 대역 아닌 주소로 바꿈 |
| 인터페이스 감지 실패 | `--iface en5 --service "USB 10/100/1000 LAN"`처럼 직접 지정 |
| xmir-patcher 웹 로그인 실패 | `http://192.168.31.1`에서 웹 초기 설정과 관리자 비밀번호 먼저 끝냄 |
| python3 오류 | Python 3.8 이상 설치되어 있는지 확인, `--stage xmir` 쓰면 venv 자동으로 만듦 |
| xmir 단계 실패 | 다운그레이드(1~3차)는 이미 끝난 상태임, 출력되는 수동 명령(`cd <xmir> && venv/bin/python connect.py` 등)으로 다시 해봄 |
| `install.sh`가 칩 미지원으로 중단 | 쓰기 전에 멈춘 것이므로 안전함, 칩과 파티션 정보로 이슈나 커뮤니티에 문의 |
| OpenWrt 설치 후 `192.168.1.1` 접속 불가 | 컴퓨터 DHCP로 되돌렸는지, 업로드 후 5분 이상 기다렸는지 확인 |
| OpenWrt 설치 후 재고로 복귀 | `install.sh` 백업과 UART 복구 필요, [xiaomi-be5000-openwrt UART 복구 문서](https://github.com/pabragin/xiaomi-be5000-openwrt) 참고 |
| 벽돌 또는 부트로더 손상 | UART 복구 안내([pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt)) 참고 |

## 6. 참고 링크

- 이 프로젝트: [be5000-downgrade](https://github.com/jeonjw85/be5000-downgrade) · [README](../README.md)
- xmir-patcher: [openwrt-xiaomi/xmir-patcher](https://github.com/openwrt-xiaomi/xmir-patcher)
- OpenWrt 설치와 복구: [pabragin/xiaomi-be5000-openwrt](https://github.com/pabragin/xiaomi-be5000-openwrt)
- 펌웨어 공식 다운로드: [README의 펌웨어 출처와 검증](../README.md#펌웨어-출처와-검증)

## 라이선스

[MIT License](../LICENSE)

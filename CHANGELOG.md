# Changelog

## [2.7.0](https://github.com/stupside/castor/compare/v2.6.1...v2.7.0) (2026-12-27)


### Features

* **cast:** try receiver seeking before reloading the stream ([17b19f7](https://github.com/stupside/castor/commit/17b19f790af4dced397a3ff5e56bab6d45b9a94e))
* **dlna:** cast audio tracks to ADTS and WAV speakers ([c30acde](https://github.com/stupside/castor/commit/c30acde96cbf8b20aece800ffd57881137bebf94))
* **media:** extend the device contract for DLNA controls and audio ([ccbae4d](https://github.com/stupside/castor/commit/ccbae4dfaaf584a2b26e8bcdad08d675c60b2a10))


### Bug Fixes

* **app:** drop a slider move that is interrupted instead of seeking or sticking ([0920a92](https://github.com/stupside/castor/commit/0920a924c6a6cae4fe4b403306d364605bc3c9df))
* **app:** keep a sheet open when a text selection ends outside it ([6b2bd70](https://github.com/stupside/castor/commit/6b2bd709cb8d38d4aed2a352c4f8594722bec080))
* **app:** keep quiet status streams open past fetch's five minute limit ([4f5158c](https://github.com/stupside/castor/commit/4f5158cfe706b7e0f5f822a81661a834aa73167a))
* **app:** keep the cast form's choices when a cast is refused ([634151e](https://github.com/stupside/castor/commit/634151ef5566ed528cc51a28e831d7791fcd6f95))
* **app:** keep the picked and pressed looks under the pointer ([d389089](https://github.com/stupside/castor/commit/d389089767ef3a875ea54ea68b8c27d6887f0c43))
* **app:** leave playback alone while a sheet covers it ([3f29ece](https://github.com/stupside/castor/commit/3f29ece03d574228d2d4bb51e6026a8935259d6f))
* **app:** say a forgotten cast is gone instead of offering to reconnect ([cc1dbbd](https://github.com/stupside/castor/commit/cc1dbbd9f68894a0c1a4dde32ef5958fd2c409f8))
* **app:** send seeks in whole milliseconds ([a414979](https://github.com/stupside/castor/commit/a414979d7f56f237952ebaeb20f3aeee99de2670))
* **app:** show which control has the keyboard focus ([5fca697](https://github.com/stupside/castor/commit/5fca6976dcadba12f5355eb4b7e5d0389a638cf1))
* **app:** stop page and row transitions when motion is reduced ([23094d2](https://github.com/stupside/castor/commit/23094d26bc030169929bbb4c2b7af4f8b5f79000))
* **browse:** clear the filter when the seasons or episodes shown change ([5befcd1](https://github.com/stupside/castor/commit/5befcd1f3a5727ca85a90525d6ef951a9d8a4b0a))
* **captions:** bound how long broken caption tracks hold up a cast ([6f2271b](https://github.com/stupside/castor/commit/6f2271b9a160dc928ab423361200c61105cfa0a9))
* **captions:** read a caption playlist as the HLS reader reads any other ([53193fa](https://github.com/stupside/castor/commit/53193fa02a0df556e21cfe22c4b53e0d9c4e4a6c))
* **captions:** read a film's segments several at once, within one deadline ([3c9a6e5](https://github.com/stupside/castor/commit/3c9a6e55e7d813ed6782ab2d0a6c2e73ad10798e))
* **cast:** give the device to the newest cast that asked for it ([51355f2](https://github.com/stupside/castor/commit/51355f261b1fdb115b78f627145e6a6c63290179))
* **cast:** keep playback and controls in sync across seeks and recovery ([7c4c43f](https://github.com/stupside/castor/commit/7c4c43ff44d8c1a85aa3829db16c39938ced224f))
* **cast:** let casts find their device while page resolutions fill their gate ([9e0584c](https://github.com/stupside/castor/commit/9e0584c31835379723571c9bfba1908698f31cb0))
* **cast:** resume from the saved position when pause is unsupported ([6ba78cf](https://github.com/stupside/castor/commit/6ba78cff6adcb7a1d0e27d99f4ad146dbbc754e9))
* **chromecast:** accept a load only when the answer names its stream ([9ffe234](https://github.com/stupside/castor/commit/9ffe2347966bd96fe2cafe00f6f4a1ae189b27e0))
* **chromecast:** ask again for captions the receiver refused to show ([aebe3ba](https://github.com/stupside/castor/commit/aebe3babc3df23cfc6c16c5c73cd6f24787f4218))
* **chromecast:** end the connection a write failed on ([5e5954b](https://github.com/stupside/castor/commit/5e5954b150314e4619cb957b9700d12ad0555959))
* **chromecast:** stop a load the receiver has not answered ([482d915](https://github.com/stupside/castor/commit/482d9157c954dceb446f2c0ff708eac8644c2fe4))
* **dash:** read a representation published as one file from the file ([df64ca9](https://github.com/stupside/castor/commit/df64ca974478664b56b781fe44a0ad82fe427097))
* **device:** command only the stream castor started ([650fedf](https://github.com/stupside/castor/commit/650fedf2d5cb5a314281fb90315cf3a7dade0f70))
* **device:** end device watches when the server shuts down ([a12ef51](https://github.com/stupside/castor/commit/a12ef51d87e78baea3165a1d801b08aef420c211))
* **device:** give a device that moved its own time to be found again ([d47c87e](https://github.com/stupside/castor/commit/d47c87e1222d82a6bee44b9d3e175d7a8e317d60))
* **device:** report the stop a device refused when its cast ends ([cb428e1](https://github.com/stupside/castor/commit/cb428e184da351d186ddba075d6a3fdbf0f7b9ae))
* **device:** say discovery failed rather than list no device when no family could ask ([22340e1](https://github.com/stupside/castor/commit/22340e1b1519e7cbb386d98ca80a9eb11dcb9846))
* **dlna:** advertise Samsung time ranges and track each fetch consistently ([18217ed](https://github.com/stupside/castor/commit/18217ed26f4db3db2162599731ea51a5076d4ff4))
* **dlna:** allow Play to wait for viewer confirmation ([63397d5](https://github.com/stupside/castor/commit/63397d593c7c083508883fa153352206086605d2))
* **execute:** free the buffers a seek or a change of rung leaves behind ([89c6dc3](https://github.com/stupside/castor/commit/89c6dc311368cfc407abcd83cbe9cba8452b5e90))
* **execute:** seek to the right place across a source clock that starts over ([fca684d](https://github.com/stupside/castor/commit/fca684d0fffa83cb3a2aa9b73bf433e1c764e1c3))
* **extract:** keep driving the page past an advertisement's master playlist ([6317c8a](https://github.com/stupside/castor/commit/6317c8aec89d52ce127b8c7c9ed9a9ac03c7eb07))
* **follow:** bound reading ahead by segments and bytes, not duration alone ([9ea5cbf](https://github.com/stupside/castor/commit/9ea5cbf67d49def09d01c285d859a94561c22d63))
* **follow:** know a segment again when a redirect moves its playlist ([ac953ea](https://github.com/stupside/castor/commit/ac953eabc510395aef245e7e15845d78c68ce9c0))
* **follow:** read every live track's opening window whoever asked for it ([8589334](https://github.com/stupside/castor/commit/85893341de4c5db8fa0be9ed95f5b6dac70a7f60))
* **health:** blame the device's link only for what it did itself ([23d34f8](https://github.com/stupside/castor/commit/23d34f83a551a08b5005550591517600848a5952))
* **health:** leave paused time out of how long a rate has stood ([a0f5215](https://github.com/stupside/castor/commit/a0f52157dacf26c4fb8157195bb0ebd365ab0673))
* **hls:** keep a preferred audio language that is muxed into the variant ([1e27972](https://github.com/stupside/castor/commit/1e27972c94924dc4527098ef7193927bae64d963))
* **hls:** read a segment duration with spaces around it ([83950f2](https://github.com/stupside/castor/commit/83950f2d8fcab1fde0b5abb3411f169f0d0821fc))
* **lend:** undo a pause of castor's whose answer was lost ([f282b60](https://github.com/stupside/castor/commit/f282b60eb43075d28b77e28a28c29aa21f83022f))
* **output:** give an HLS stream room for its fragments at UHD rates ([b7661ee](https://github.com/stupside/castor/commit/b7661ee7ecf5f2198c281c3df186aeaa29b33687))
* **roku:** give the channel install its own minute rather than the connect budget ([cfb194e](https://github.com/stupside/castor/commit/cfb194e32d13ed7a9e434284c77770a003ccb182))
* **source:** keep a link's credentials on its own site ([c434882](https://github.com/stupside/castor/commit/c434882d2caaa5f14a00fa774b0420399beb4859))
* **source:** keep a source whose links, clocks or pages misbehave ([268d7f5](https://github.com/stupside/castor/commit/268d7f583d1339cc6dc1dfc266b388e35b8cb7c9))
* **splice:** carry time on past where an MPEG-TS clock starts over ([2c22223](https://github.com/stupside/castor/commit/2c22223606b10be2f17a10dc79d5fb42fe2b1163))
* **splice:** find Opus, DTS and TrueHD sound in a buffer ([a80af77](https://github.com/stupside/castor/commit/a80af772dc466f5be115f8aa5b765098a25e58b9))


### Performance

* **cast:** reuse buffered media across receiver seeks ([edd1fff](https://github.com/stupside/castor/commit/edd1fff8fd7203b2ff39dfa45c0f7f56e9572a01))


### Refactors

* **app:** name devices in the devices feature ([2798599](https://github.com/stupside/castor/commit/2798599f67f9a9fcdfdeae811d8235620f28e6ac))
* **app:** split watching a cast and its controls out of the watch page ([38539a9](https://github.com/stupside/castor/commit/38539a992ef1d23471b0d0cd2792bbac2dffe991))
* **cast:** drop the failure codes no cancel cause carries ([918785b](https://github.com/stupside/castor/commit/918785be782912bbf63023023f6934854e34c4ec))
* **cast:** let one owner decide each move of a cast ([4695db8](https://github.com/stupside/castor/commit/4695db8abf626cd8ef9fcfd8e3db83ff4a7dd53d))
* **execute:** give each read of a rung a scope of its own ([0e058c2](https://github.com/stupside/castor/commit/0e058c29f8f514bb866c0751d241daa4315f5782))
* **execute:** give the cast one current read and one way to cut ([95daa69](https://github.com/stupside/castor/commit/95daa69734bbd5fe898e92f0042e9b77cf78571d))
* **execute:** keep the watches of the playing phase together ([0299bf7](https://github.com/stupside/castor/commit/0299bf75b4caae0eb94d0893125aa3a37d21abde))
* **execute:** run an attempt as plain steps and watch only while it plays ([ef3ab3d](https://github.com/stupside/castor/commit/ef3ab3d33286ac79917f2d990efc159c81a8e737))
* **follow:** give reading ahead its own type and lock ([734bec4](https://github.com/stupside/castor/commit/734bec4b42fee9a0354a9661f96489fa67e5ddf3))
* **health:** measure what is made, taken and played apart ([a5ca035](https://github.com/stupside/castor/commit/a5ca035013b1f1e9c897c348c8bd122c32dba5f6))
* **health:** read each port of a watch on its own ([28c5757](https://github.com/stupside/castor/commit/28c57574d7eef57c449f4a25d8315d77c79a303b))
* **lend:** let the device alone keep who holds it and where it plays ([eb2a7f5](https://github.com/stupside/castor/commit/eb2a7f5969af22c25943a483d120ff98a874f1c7))


### Build System

* **deps:** bump semver ([#106](https://github.com/stupside/castor/issues/106)) ([d50e7e7](https://github.com/stupside/castor/commit/d50e7e7d76845c1b9f117ad130027c85a4c404b9))

## [2.6.1](https://github.com/stupside/castor/compare/v2.6.0...v2.6.1) (2026-12-14)


### Bug Fixes

* **api:** restrict listed casts to public metadata and validate response fields ([a7407d7](https://github.com/stupside/castor/commit/a7407d791569b09599e433d0b13fe45113416d75))
* **app:** regenerate device bindings for the split container enums ([2f2a3b1](https://github.com/stupside/castor/commit/2f2a3b1a8381a4aca5f49c6ed1a351600385efa9))
* **execute:** join producer watches and discard completed operations on seek ([19babbe](https://github.com/stupside/castor/commit/19babbe2db992367d244867e9750f4a60b8d117f))
* **execute:** measure remaining playback independently of the drain timer ([4fecdd2](https://github.com/stupside/castor/commit/4fecdd290e7e6a65725352aa99a693f4e1f0781c))
* **execute:** release superseded reads and join retired seek scopes ([e80e317](https://github.com/stupside/castor/commit/e80e3179bb2ec10dbb93f1be139d6269cc883ca0))
* **lend:** reconcile viewer and buffering pauses with ordered device readings ([cc7c166](https://github.com/stupside/castor/commit/cc7c166bcd2711ca545439644e48fa8724176a4d))


### Refactors

* **cast:** model playback routes and timelines with distinct types ([b02b0cf](https://github.com/stupside/castor/commit/b02b0cf1dc78a68e7987cfd062898a60b1e490aa))
* **execute:** group encoder pacing and warmup estimates in production ([1a6e2ed](https://github.com/stupside/castor/commit/1a6e2ed4c27718c272287e59c55de124d1aa2ffa))
* **proto:** distinguish progressive and playlist containers on device commands ([835a25a](https://github.com/stupside/castor/commit/835a25a83d780b6694cbe4ba3ad86e1c1976c928))

## [2.6.0](https://github.com/stupside/castor/compare/v2.5.0...v2.6.0) (2026-12-13)


### Features

* **app:** rebuild the admin on StyleX ([60eb66a](https://github.com/stupside/castor/commit/60eb66ac5fa8a00c411d0a7aefb29f0c65f031d1))
* **cast:** keep the machine from idling to sleep while casting ([8d34486](https://github.com/stupside/castor/commit/8d34486281a9b6b101555eb14c08051f80232b12))
* **cast:** pause, resume and seek a cast through the API ([6922786](https://github.com/stupside/castor/commit/69227865d9dc5530a177a75620b6571bcc36218d))
* **cast:** replace the cast playing on a busy device ([96a7720](https://github.com/stupside/castor/commit/96a77201f1cb517875114e8d5d5439c44396b6c6))
* **cast:** say when a playlist lists its own captions ([8307d5b](https://github.com/stupside/castor/commit/8307d5b3506e682419c10631ea51ac47da3b8f38))
* **cast:** show the captions a stream is given with ([27944e6](https://github.com/stupside/castor/commit/27944e61023ea79178028825eec48e51619041ef))
* **chromecast:** discover receivers over IPv4 and IPv6 mDNS ([7b6a144](https://github.com/stupside/castor/commit/7b6a144f4392e4b5b56ed53273e4cd3cdb0638ff))
* **chromecast:** show the captions a playlist lists itself ([989d951](https://github.com/stupside/castor/commit/989d951900a0c46cc82ee890f7c0279b374553f9))
* **device:** follow the devices as they come and go ([26b87ac](https://github.com/stupside/castor/commit/26b87acebf85bc71de4de4d25eac74fc986657d9))
* **device:** share one lifecycle between device families ([07acb90](https://github.com/stupside/castor/commit/07acb9006b79bea8079cad69ed71db9fc7769b41))
* **encoding:** encode on MediaCodec where the host declares it ([3423ba1](https://github.com/stupside/castor/commit/3423ba127a2855e3b211a9430e7a8ef4e402ccb1))
* **encoding:** let the host choose how hard software encoders work ([c2bc423](https://github.com/stupside/castor/commit/c2bc42321e20bfab7e8d498848724c7cc75ad3a0))
* **hls:** log requests for the captions at debug ([1aa5c36](https://github.com/stupside/castor/commit/1aa5c36c676fec6a42952c6f50b10ed3d04371a2))
* **machine:** add Take, to fire an event only where it fits ([c4a4c00](https://github.com/stupside/castor/commit/c4a4c00c777528e0a12981a465ab309a1294ed39))
* **subtitle:** cut the audio window where it is quiet ([a81fc03](https://github.com/stupside/castor/commit/a81fc03e7af896236e6a35ebe92cba3f8d8feec8))
* **subtitle:** fit cues on two short lines ([62b107d](https://github.com/stupside/castor/commit/62b107d87fee87a7fb367fec0eeb86b4a71ddba2))
* **subtitle:** log at debug what each window heard ([b2f4ea2](https://github.com/stupside/castor/commit/b2f4ea29fbb890f66efb424701d128bbad0df05d))
* **whisper:** use the base model by default ([23fe73b](https://github.com/stupside/castor/commit/23fe73bdee39efe76552e83340271a000c2b02e3))


### Bug Fixes

* **api:** name the server behind a failed call ([c3bbe8f](https://github.com/stupside/castor/commit/c3bbe8f725a6ac56912aaa4d7e060df9c3065ebd))
* **app:** hold a seek until the device reports where it moved ([41e6342](https://github.com/stupside/castor/commit/41e6342f42ed111f5c785a370701cbddf949a6cf))
* **app:** keep the player's shortcuts after a player button was clicked ([84683b2](https://github.com/stupside/castor/commit/84683b2725f1985d9dd4ff0b56a8e7e9899b9c23))
* **app:** keep the time played since the device's last report across a pause ([1e89dd8](https://github.com/stupside/castor/commit/1e89dd82f48a9f6550bf0208c1c8695405bddd35))
* **app:** regenerate the admin's proto types for the playlist segments field ([f58a8cb](https://github.com/stupside/castor/commit/f58a8cb0a94b5f95afc807ed579b2c26d5869447))
* **app:** tell a stream's client why the API cannot be reached ([d06bc63](https://github.com/stupside/castor/commit/d06bc6324ee1e5d6563d036d9e1fa3d6268c88a5))
* **app:** update Next.js and React and patch the ESLint dependency tree ([a7b8c45](https://github.com/stupside/castor/commit/a7b8c45a9d75d026bc8aa54a4bded2978723962d))
* **cast:** answer a resolution the shutdown cut off as the shutdown it was ([b6b3b0d](https://github.com/stupside/castor/commit/b6b3b0dd7d447c44f4fcb4e10758fd4323a04b5b))
* **cast:** ask the device where it got to when a playlist's encode fails ([dafaf07](https://github.com/stupside/castor/commit/dafaf07cd4d0f3315c39cb028dcd4f2c195b5e54))
* **cast:** begin a watch from the rate its delivery is made at ([1f77123](https://github.com/stupside/castor/commit/1f7712359c3f50c36680b47e3b559e557eb9e134))
* **cast:** blame a wedge on the encoder making the delivery when it wedged ([74096df](https://github.com/stupside/castor/commit/74096dfaa92fa628dec0f1e3271f2a0ca1525a40))
* **cast:** cut a rate change no later than the cut it replaces ([723e2fd](https://github.com/stupside/castor/commit/723e2fda6e73d3b9f922891d2401db09d10ed6dd))
* **cast:** keep what prompted each revision in the refusal ([deb3a9b](https://github.com/stupside/castor/commit/deb3a9bcbcd1f3c2124d21038a2191daafb60120))
* **cast:** let web receivers read the HLS castor makes ([0e2c20f](https://github.com/stupside/castor/commit/0e2c20fbdca132b943366e671f4d94365b652870))
* **cast:** make an encode that fails or hangs again in software ([0e8fb69](https://github.com/stupside/castor/commit/0e8fb691b1999b3e5b4729ea2a059127deb2a0de))
* **cast:** resume a live cast whose encoder died while it played ([5f36845](https://github.com/stupside/castor/commit/5f3684566d5beb02e9117eacdeff9c56236a8564))
* **cast:** retry a read or remux in software when its hardware encode exits ([96d7468](https://github.com/stupside/castor/commit/96d7468e7da2b3dcefa12b26c6c98577e0654998))
* **cast:** serve a live cast as HLS before what the device lists first ([a4bab00](https://github.com/stupside/castor/commit/a4bab0001b8209842907b3c0942ae424211c57ab))
* **cast:** tell a device when a stream has no end ([ca4dee0](https://github.com/stupside/castor/commit/ca4dee0e41e439079a9d7cf1f0d3efc1f8b1e9f8))
* **chromecast:** ignore initial idle and stop selecting tracks after playback ([0984001](https://github.com/stupside/castor/commit/0984001a3f95a2f43af4d98942ddb0e425bd9ddb)), closes [#83](https://github.com/stupside/castor/issues/83)
* **chromecast:** leave a newer cast playing when an earlier load is cancelled ([1315ace](https://github.com/stupside/castor/commit/1315aceb7a3e750e85a3edb92e069647d0a060c1))
* **chromecast:** log the error code the receiver gives for a failure ([c26d7b4](https://github.com/stupside/castor/commit/c26d7b460e9fdc88345890a8d4432ac15204defa))
* **chromecast:** name the receiver's error code in the error a cast ends with ([eedca98](https://github.com/stupside/castor/commit/eedca98dc2cc3d8ac3a571bbb1a79da73eb98135))
* **chromecast:** retry rejected TLS handshakes within the dial deadline ([a3a86da](https://github.com/stupside/castor/commit/a3a86da70338ca3e1ee4f8080b41d874608ca2d8))
* **chromecast:** say how a lost Cast connection ended in the gone error ([b2d6f8f](https://github.com/stupside/castor/commit/b2d6f8f3ae9874cc7f710f46b6c4b0628a71a778))
* **chromecast:** say when a playlist is cut into fMP4 ([cc6f462](https://github.com/stupside/castor/commit/cc6f46249e274a76492da2a5ffba98a8212b8797))
* **cli:** preselect in the picker the device a cast would target ([467e97a](https://github.com/stupside/castor/commit/467e97adf9b9139351398f870402cb1495ce5344))
* **deps:** move to Go 1.27.4 for a known vulnerability ([876a0cb](https://github.com/stupside/castor/commit/876a0cb1412a240a9749d0f3c5b434fba6718202))
* **discovery:** reach a TV by an address its network holds ([f16f09a](https://github.com/stupside/castor/commit/f16f09aa513aad23bc8f760a656a9ca3709e28ab))
* **dlna:** admit the sound an SCTE transport stream profile allows ([b3fc905](https://github.com/stupside/castor/commit/b3fc9051c4d8cf9b20f31b6432be99ef7f7424e9))
* **dlna:** carry a cancel's cause from where the end of the context is seen ([5bcbb90](https://github.com/stupside/castor/commit/5bcbb9029b02dbdea9b191f2627c667fa786b73f))
* **dlna:** count a playhead seen moving only for the stream it was asked of ([dfd43f6](https://github.com/stupside/castor/commit/dfd43f6f324a56b589d69e331626a19005b7b7cb))
* **dlna:** give a container named without a profile the family default ([abb371d](https://github.com/stupside/castor/commit/abb371db9117186b4e033211c608378041dfd1ff))
* **dlna:** ignore a stopped renderer's position and replace a paused stream ([4fd5f76](https://github.com/stupside/castor/commit/4fd5f76ee5fabe374e8886260a54d2cafc794196))
* **dlna:** keep a bracketed IPv6 host whole when searching it over SSDP ([4e5526c](https://github.com/stupside/castor/commit/4e5526c9a5a71c39e24b8082d2e50c75f5e17416))
* **dlna:** keep a renderer's own entry for a profile that admits several sounds ([82a7b1c](https://github.com/stupside/castor/commit/82a7b1cbf2b55867d2b6f7bae5830a721862b602))
* **dlna:** preserve advertised captions and offer SubRip on Samsung renderers ([b202c4c](https://github.com/stupside/castor/commit/b202c4cb43dc90dfc2007aebfb0490fc1f330f6f)), closes [#102](https://github.com/stupside/castor/issues/102)
* **dlna:** search a typed address on SSDP's own port ([95cbe34](https://github.com/stupside/castor/commit/95cbe34de88868cee1aad228a022c03af6981245))
* **dlna:** search from every LAN address and read descriptions together ([0129af4](https://github.com/stupside/castor/commit/0129af486d162506a28fa55616c4b457e5e7df0e))
* **dlna:** stop only castor's stream when a cast ends ([d5d53d9](https://github.com/stupside/castor/commit/d5d53d9a42952d3f60556a85bbbd6a8b6c83277f))
* **dlna:** verify the requested stream before accepting a failed Play response ([28b4cb2](https://github.com/stupside/castor/commit/28b4cb2a9d536348ead0e6e18772cff7a29be8fc)), closes [#101](https://github.com/stupside/castor/issues/101)
* **e2e:** bind SO_REUSEPORT through x/sys so Linux builds ([8040903](https://github.com/stupside/castor/commit/8040903c5fb99af399bd2ff727c4c81b9d79095c))
* **e2e:** stop throttling at the viewer deadline and share playback defaults ([d44044d](https://github.com/stupside/castor/commit/d44044dd81be10fb6d8c27e07fb31059fd3f2863))
* **encoder:** retire crashed or stalled hardware encoders across casts ([d69ed53](https://github.com/stupside/castor/commit/d69ed53f31e36aac094166abf38cab34f334e04e)), closes [#89](https://github.com/stupside/castor/issues/89)
* **encoding:** bound inter-track buffering for paced live inputs ([bcf49e0](https://github.com/stupside/castor/commit/bcf49e0f13cd1937222a4a2578d42cb88394d4ca))
* **encoding:** encode segments without their config in software on MediaCodec ([2cda636](https://github.com/stupside/castor/commit/2cda6369f8ad63bda76e8c936101f078a734d4d1))
* **encoding:** preserve late video timestamps after frame rate filtering ([bc6dd9f](https://github.com/stupside/castor/commit/bc6dd9f5ec48b854ed3edef15952a2aab72470e1))
* **encoding:** put a resumed read's transcription on the clock of the video it captions ([01ba98e](https://github.com/stupside/castor/commit/01ba98ef9565f2758f0e3a8ec2a62c491ea2f8a0))
* **encoding:** tone-map HDR once frames are shrunk ([267187b](https://github.com/stupside/castor/commit/267187b5fdeff03022a2764cbed339c122188760))
* **execute:** give a read's timeline back when the read ends, and join the seek it replaced ([d69f292](https://github.com/stupside/castor/commit/d69f292aab29eae9f2536df012923bc5d523dfe7))
* **execute:** quote an encoder's complaints once in the fault it ends a cast with ([e41683a](https://github.com/stupside/castor/commit/e41683af67b954059c67b58c2e9e9ba19898a95d))
* **execute:** read a seamed program on a clock ffmpeg rebases ([2fb0e85](https://github.com/stupside/castor/commit/2fb0e857eb59ba72b489d90339f404abbafa870b))
* **execute:** withdraw a rate change still waiting once the rate made is asked again ([47dfe1b](https://github.com/stupside/castor/commit/47dfe1ba60c786570bf6dc070620fa63f0ecb38e))
* **ffmpeg:** distinguish native Windows crashes from process termination ([b9ca296](https://github.com/stupside/castor/commit/b9ca296ee3f7bb3cba2f83cb620d612b6d4bd23a))
* **follow:** keep live timeline updates between reader requests ([112f251](https://github.com/stupside/castor/commit/112f251cff6422074d0ce6dac353dbf5d79eaba0))
* **follow:** report cancellation after joining the inspection origin ([0a6b0fb](https://github.com/stupside/castor/commit/0a6b0fb00af2031dfe1bfc6904307f45422072b2)), closes [#96](https://github.com/stupside/castor/issues/96)
* **follow:** sample companion tracks together for inspection and playback ([0f582de](https://github.com/stupside/castor/commit/0f582de14c442ec4f8bc160f9351734c8edb3590))
* **go:** upgrade to Go 1.27.5 and replace vulnerable dependencies ([da5aee0](https://github.com/stupside/castor/commit/da5aee051dfc5464c6ec6f316995dd1884f05396))
* **health:** leave a device playing on the reading that finds its new read empty ([eff0928](https://github.com/stupside/castor/commit/eff0928d9d9f08651e9c5c11c3d112c218a57d36))
* **health:** measure captioned streams through published fragments ([3a9b9c7](https://github.com/stupside/castor/commit/3a9b9c7092d8613a0d941432c4ac2a4de9130336))
* **hls:** hand a playlist over once a device can start on it ([ad361d2](https://github.com/stupside/castor/commit/ad361d2d9fba95b30d613a19f74875b235134361))
* **hls:** watch a segmented cast through the fragments the device fetched ([3a7c1ea](https://github.com/stupside/castor/commit/3a7c1ea71482e098d2366e5e7493d40db68ebb00))
* **lend:** drop what a device said when asked before castor pressed it or handed it a stream ([0e8fa8d](https://github.com/stupside/castor/commit/0e8fa8d61cac16449a2f161a369698aa0323aa30))
* **lend:** let a device's own remote hold the pause it made ([9f8efbe](https://github.com/stupside/castor/commit/9f8efbe60a1d1be4587b6e2dcba4cf6137ff9774))
* **lend:** poll from the latest reading and coalesce pause holders ([0ba6cff](https://github.com/stupside/castor/commit/0ba6cff3efc9bb27b51463ac3067302f61fbf7ad)), closes [#97](https://github.com/stupside/castor/issues/97)
* **machine:** reject unknown events that reuse a registered label ([663f1d5](https://github.com/stupside/castor/commit/663f1d5a0e7f0be55e25b4832146cdffe2690331))
* **media:** check direct playback against the measured default audio track ([b0336d9](https://github.com/stupside/castor/commit/b0336d93d3112064cf83251516224fd5aeab09a1)), closes [#94](https://github.com/stupside/castor/issues/94)
* **mediaclient:** name a stop grace that ran out once ([6dfd88a](https://github.com/stupside/castor/commit/6dfd88a72db1edb56119b5e7db3873521239e7e6))
* **media:** play sound above what devices play nowhere, handed over or copied ([6f9b26f](https://github.com/stupside/castor/commit/6f9b26f81eb767cc6a55a7bdc9ecb627543f3083))
* **mediaserver:** hand devices an IPv6 address when the LAN IPv4 is a CLAT one ([cb30e9a](https://github.com/stupside/castor/commit/cb30e9a066cdbe5d1739a878837df683e4f9600b))
* **probe:** record only the input starts ffprobe measured ([0cf286c](https://github.com/stupside/castor/commit/0cf286c6fff4fbd2e8db37cda0842cfa9610a78e))
* **progressive:** serve a live delivery that declines ranges whole, whatever range is asked ([6d4c106](https://github.com/stupside/castor/commit/6d4c106c3c6874949cd2c37457f523dfeca109ec))
* **progressive:** serve a live stream whole for a range it cannot read ([45fb18b](https://github.com/stupside/castor/commit/45fb18b63e888c6178b6ae10f369bb0441667b06))
* **recovery:** quote a process's own lines only where a process failed ([c174a67](https://github.com/stupside/castor/commit/c174a6754d1fda9590bdb0d9be646dd8aabe0a1e))
* **recovery:** settle consecutive seeks and preserve cleanup failures ([cb0513b](https://github.com/stupside/castor/commit/cb0513b8d010b3b897d09d3283bd5655aa933d2f)), closes [#104](https://github.com/stupside/castor/issues/104)
* **roku:** leave a channel the viewer moved to when a cast ends ([9423cf9](https://github.com/stupside/castor/commit/9423cf9b69e615caaba60fed8b38e0bc401fdfbc))
* **roku:** search SSDP from every LAN address ([a55478a](https://github.com/stupside/castor/commit/a55478ad7f88452c24d9b8914589d59b188748c2))
* **scraping:** answer an extraction the shutdown cut off as the shutdown it was ([537528f](https://github.com/stupside/castor/commit/537528f6e6f4fcdd155925b8c6b0d7dba83af079))
* **scraping:** let a link the contract refuses cost only itself ([b631f81](https://github.com/stupside/castor/commit/b631f816b81a204df64f06520a9e7830d42e2ce9))
* **source:** decode segment envelopes and track observed encodings across transports ([30e4b0d](https://github.com/stupside/castor/commit/30e4b0d5f6fc05639413af49c01c287088bdf2d9))
* **splice:** keep audio monotonic across encoder switches ([a997dea](https://github.com/stupside/castor/commit/a997dea76990901a043d669353748bd519d0bb81)), closes [#100](https://github.com/stupside/castor/issues/100)
* **subtitle:** commit words that never settle ([12035a6](https://github.com/stupside/castor/commit/12035a66236ec72565386f0b09cb81e8981a260f))
* **subtitle:** label generated captions with their language ([39d5dfe](https://github.com/stupside/castor/commit/39d5dfe5031fc7b1b49ccf2697746056d35e0495))
* **subtitles:** ask Whisper for the two-letter code of a three-letter preference ([7c64bfb](https://github.com/stupside/castor/commit/7c64bfb2db544a98a29828572015152653ca480f))
* **tui:** end on a signal as a stop, not an application error ([40cca13](https://github.com/stupside/castor/commit/40cca130993ad2afef5a989cb2ad5af621bee32f))
* **tui:** leave a show still loading behind when the genres open ([35a0afd](https://github.com/stupside/castor/commit/35a0afd38527263e3fccd2c85e314a51327aa582))
* **tui:** restore a tab's cursor only from rows it showed ([edae8c2](https://github.com/stupside/castor/commit/edae8c26a4cbff0d8bb6d8baadc71d3759d5f3ec))
* **tui:** start no program on a done context ([b0846d9](https://github.com/stupside/castor/commit/b0846d906defba76b49e89fe44d132d90664ae47))
* **whisper:** keep the worker alive on Ctrl-C ([b291e15](https://github.com/stupside/castor/commit/b291e15cac294d1bab498d49c5707c2427dea047))


### Performance

* **hls:** measure a rung's height only for a choice still to make ([c67d4d7](https://github.com/stupside/castor/commit/c67d4d7246f37c26d949a853c9535e323fe90e4b))


### Refactors

* **admission:** let work in and join it through one gate ([2df7750](https://github.com/stupside/castor/commit/2df7750edc97b4626af37167c165993f1f9ff175))
* **api:** drop the external device discovery nothing calls ([97dacdb](https://github.com/stupside/castor/commit/97dacdbe5d2323b5960b0548539942e74b504fc9))
* **api:** latch the end of a cast in one place ([3bcde5a](https://github.com/stupside/castor/commit/3bcde5ad5b4fbd8b492810f5569eca22db31c10b))
* **api:** the cast service reaches the media server through a port the client fills ([0097577](https://github.com/stupside/castor/commit/0097577cb2d344a8ced03aabc1b23c3572c5a040))
* **captions:** centralize caption format selection ([dab4056](https://github.com/stupside/castor/commit/dab4056d7fa4c30e514986c66cbb7c4ea894134c))
* **cast:** let web receivers read every response from where all are published ([9e47660](https://github.com/stupside/castor/commit/9e47660adb779960bdaeddb16553bb6aeae4645e))
* **cast:** stop an attempt and a session the one way when an event is refused ([9cc283d](https://github.com/stupside/castor/commit/9cc283d28b625a763ad2b4fd7b9062cda6c022e7))
* **chromecast:** follow a Play with the shared lifecycle ([6966b29](https://github.com/stupside/castor/commit/6966b29446b7fb4de4bb5039d2777d764add757c))
* **chromecast:** show the receiver's own captions once, as a machine ([d7859f9](https://github.com/stupside/castor/commit/d7859f9079527c3ab41c08af37c1ae0b49516c65))
* **config:** drop the wrappers around the resolver and scraping sections ([1ebd0ec](https://github.com/stupside/castor/commit/1ebd0ec550b1bd638798350ac999e3febf8f04d7))
* **dash:** split a templated timeline from a numbered one and test its limits ([3aa29bc](https://github.com/stupside/castor/commit/3aa29bc6d3db01df01fa8ea10085bc71b6d1a88a))
* **device:** avoid repeating the playing transition ([acd9fff](https://github.com/stupside/castor/commit/acd9fff6f733626b31288ac7c20c87e08bcfa8ae))
* **device:** name a pinned device's endpoint in its family, not the lease ([fc41e7c](https://github.com/stupside/castor/commit/fc41e7c2237a45f32a5cea0b1d891206ae484a3e))
* **dlna:** ask the UPnP error code directly where a locked transport is retried ([072721e](https://github.com/stupside/castor/commit/072721e67fddaf63060457da0c40bc81f2d2a07a))
* **dlna:** drop a container check the next one already makes ([183a618](https://github.com/stupside/castor/commit/183a618186c228d409ebc9aba390f256be087c0d))
* **dlna:** keep the playhead flag on the stream ([d9c9a05](https://github.com/stupside/castor/commit/d9c9a0592f977334cf47630bdb52616a8f7c5493))
* **dlna:** wait for the end with the shared polled playback ([75e9f47](https://github.com/stupside/castor/commit/75e9f474243210c59199a7774c45403bddeec32c))
* **e2e:** share the binary and service startup across topologies ([eeee926](https://github.com/stupside/castor/commit/eeee92695ccf9890ccca400dc25d9c88892b8f4a))
* **e2e:** simplify receiver dispatch and stream measurements ([07aa34e](https://github.com/stupside/castor/commit/07aa34e7fe2cfcab7afaad78eae8395336b2369a))
* **encoder:** give each encoder vendor its own package ([dc5ced2](https://github.com/stupside/castor/commit/dc5ced2af5a210936a2317a1ca666d397e647d4d))
* **encoding:** drop the clock-cut rule the segment rule already covers ([5f311b0](https://github.com/stupside/castor/commit/5f311b06c2c6cb2bfe96f9c3584cfd54f7660896))
* **encoding:** leave the quality target out of the average-rate guard ([7bbfd31](https://github.com/stupside/castor/commit/7bbfd3122a1db92758b98cbdf07ed684bbb2c290))
* **execute:** a lent device always has a playhead, so the watch asks it without a type assertion ([47fcf56](https://github.com/stupside/castor/commit/47fcf56eb28ebeda16ccaaf69eed63d9ee61d4ad))
* **execute:** drive preparation and resource ownership through the attempt lifecycle ([1e8aa4e](https://github.com/stupside/castor/commit/1e8aa4ee69f15f31b7e747e75e4ae1b65fa7a12b))
* **execute:** isolate track inspection and encoder process ownership ([ff9bb61](https://github.com/stupside/castor/commit/ff9bb61d428e7dc1799b6bbb52d619892c2ecf5c))
* **execute:** split the attempt run into machine, placement and hand ([7457bdc](https://github.com/stupside/castor/commit/7457bdc302f504c21332aa70e512ed4307a51dd9))
* **health:** split the watch into the watch, its faults and its tracker ([4cf06b6](https://github.com/stupside/castor/commit/4cf06b6a0021167101ae77fc4b7eed96972336f5))
* **health:** type the reasons a cast is not asked for more ([38515ef](https://github.com/stupside/castor/commit/38515ef07d09712b23b5e4212ff6bd0cb61459cd))
* **hls:** read a caption fragment in steps and test the moof without its mdat ([3c691cf](https://github.com/stupside/castor/commit/3c691cf49d089427021cda0f4f0432e5d6c83739))
* **hls:** serve the captions the writer settled, never recompute them ([f1e6e73](https://github.com/stupside/castor/commit/f1e6e733cf9195dd82c38281c3a65376a9f7a38b))
* **hls:** state once that castor cuts its playlists into fragmented MP4 ([8b1b094](https://github.com/stupside/castor/commit/8b1b0943a2a6bc8db8315c2d5978ed5de2891ba1))
* **lend:** hold a device exactly while it streams, as a machine ([82972c9](https://github.com/stupside/castor/commit/82972c951fe3bcea2b7db677407702d564ed2d78))
* **machine:** refuse a table that cannot mean what its author wrote ([25e1fd1](https://github.com/stupside/castor/commit/25e1fd13c3df535cef87057625b1eef26fb3f911))
* **media:** name every recovery action by the contract ([5f20511](https://github.com/stupside/castor/commit/5f20511446f3ec3f9bbe7f65fbb6837df57cb4b4))
* **media:** open every source with the arguments its reader opens it with ([a870c67](https://github.com/stupside/castor/commit/a870c675395e9e66032e82d85606b3c4ddc943e3))
* **media:** state once that only a deinterlacing device plays an interlaced picture ([14e3fe3](https://github.com/stupside/castor/commit/14e3fe3ec5b95ebeb6635540119630be29394baf))
* **output:** select splice support by container and serve caption sidecars ([38fb8e3](https://github.com/stupside/castor/commit/38fb8e312141a4a2771f0356f82ac301cd652a43)), closes [#102](https://github.com/stupside/castor/issues/102)
* **output:** share teardown and run adapter conformance tests at the output boundary ([ed256a4](https://github.com/stupside/castor/commit/ed256a437c23916a4c487f9b8df7f1c4b000d23c))
* **progressive:** split the stream into tail, ranges, time seek and serving ([8a4f5e8](https://github.com/stupside/castor/commit/8a4f5e87f80e0829654a5b9f4d0e6acbc372278d))
* **proto:** state the contract's rules with protovalidate's built-in checks ([9fd7afa](https://github.com/stupside/castor/commit/9fd7afaea7e07d84b7eb69939b9f7cab9290ee5f))
* **roku:** name the states of the player ([e29a7a7](https://github.com/stupside/castor/commit/e29a7a79350ad0d277d70088b7312b48a73839c6))
* **roku:** wait for the end with the shared polled playback ([9060b9b](https://github.com/stupside/castor/commit/9060b9b09067c9ced84bb787273ed8d7220614ea))
* **session:** remove unreachable cancellation during startup ([c678084](https://github.com/stupside/castor/commit/c67808433e3a8cde9e6d79f7c5a9780b0bdfee54))
* **settings:** spell proto enums in configuration by their contract names ([5a7f456](https://github.com/stupside/castor/commit/5a7f4560bbab0a9b2073c98e7e576011ea10b6aa))
* **subtitle:** split what is heard from what is committed ([0fdfa34](https://github.com/stupside/castor/commit/0fdfa3497760bc0f1e086b83f0558c4e37c1392e))
* **subtitle:** take the cue distance with max ([a600c9a](https://github.com/stupside/castor/commit/a600c9a9c121a5b1938c27357887e7a31c37bd21))
* **transport:** name a server's address and token with one type ([2418ab2](https://github.com/stupside/castor/commit/2418ab28bc0a3cbf4bbd800a90a0dea01f1fb024))
* **whisper:** encode the worker protocol with json v2 ([33fd74b](https://github.com/stupside/castor/commit/33fd74b9fae644bff02cc8b46253f20bf66e5f00))


### Documentation

* **architecture:** say how a failed cast resumes and a failed call is named ([fae7f05](https://github.com/stupside/castor/commit/fae7f05077ad003ceeb2a8764b29bac7de5446a0))
* **config:** show where a host declares its hardware encoders ([42e0fc7](https://github.com/stupside/castor/commit/42e0fc75f59542ab4b189d638384dfca6656f1e1))
* **readme:** list the LG C2 as tested over DLNA ([e09399b](https://github.com/stupside/castor/commit/e09399b8036505be1c1a1d74490d8efbb9a02da2))
* **readme:** redraw the mascot as a gopher in a beaver costume ([a879ed2](https://github.com/stupside/castor/commit/a879ed2d42c22d23048b00a0e1034ba6de846eaa))


### Build System

* **app:** update Next.js to 16.4.5 ([15122f8](https://github.com/stupside/castor/commit/15122f8d7406a817776fb069474bc5e41b38c890))

## [2.5.0](https://github.com/stupside/castor/compare/v2.4.0...v2.5.0) (2026-10-27)


### Features

* **cast:** let the interactive cast run without a configured device ([61c8490](https://github.com/stupside/castor/commit/61c8490ec06070a82c0bb7687f093974683eec0b))
* **settings:** read the user's config directory, then the working directory's ([a726b44](https://github.com/stupside/castor/commit/a726b444e5631e43efb7be202edd10b8130e3f18))


### Bug Fixes

* **deps:** move to Go 1.27.3 and next 16.4.3 for known vulnerabilities ([f16ef1f](https://github.com/stupside/castor/commit/f16ef1f910e1f0cb2f600b81bcb9c9c6648f0ace))
* **settings:** check required sections and name failures by config key ([71a077c](https://github.com/stupside/castor/commit/71a077c192f9fbf4d74686df666649015054d0f0))


### Documentation

* **architecture:** update the architecture documentation ([15d0616](https://github.com/stupside/castor/commit/15d0616aca5f731728f60f39bc6856056d2efcba))
* **contributing:** require Go 1.27.1 and set out what castor will not take ([54d4398](https://github.com/stupside/castor/commit/54d4398e2ac622ff2caeb33c1953af33c861c5b2))
* give telemetry its own section in CONTRIBUTING ([ea35704](https://github.com/stupside/castor/commit/ea35704eadedd5210779a1b608c47edf25d375f6))
* **readme:** add a table of the platforms castor runs on ([2410b80](https://github.com/stupside/castor/commit/2410b802c227eafa1d19593c97316d4b48e8e40a))
* **readme:** list community projects, starting with castor-android ([435ea38](https://github.com/stupside/castor/commit/435ea38fd27a1067dcbbd8c481d274bb4c2a60e2))
* **readme:** rewrite as a short onboarding page ([02ef689](https://github.com/stupside/castor/commit/02ef6895fb72ba69a9dee9266a455ee5d64de0b9))
* **security:** report vulnerabilities privately and warn about open servers ([61e4908](https://github.com/stupside/castor/commit/61e49088441edf46cce704e4d73a94453b80124a))


### Continuous Integration

* scan Go and app dependencies for vulnerabilities ([87307d4](https://github.com/stupside/castor/commit/87307d4288f5986b18030ee7032cd9c008ac88a1))

## [2.4.0](https://github.com/stupside/castor/compare/v2.3.0...v2.4.0) (2026-10-26)


### Features

* **cast:** begin a cast at a position ([c3fde9f](https://github.com/stupside/castor/commit/c3fde9f41ab9d87495388ab7ff438ccc1ef75d09))
* **cast:** follow the device's link while it plays ([c7c3af8](https://github.com/stupside/castor/commit/c7c3af827c029adc7aa67efd7e0eba2c5a91c5ce))
* **cast:** go back to a better ranked link once the cast plays well ([0162f91](https://github.com/stupside/castor/commit/0162f9186e8bc7504e46d07877e542cfeb6602fc))
* **cast:** let the device play out what it took before stopping ([d0caa8d](https://github.com/stupside/castor/commit/d0caa8d335469ebd7292013656fa51d60527a495))
* **device:** report the device's position and its viewer's pause ([0408dd5](https://github.com/stupside/castor/commit/0408dd5efe72c977d6f60fde01618cf3e14f6d58))
* **dlna:** seek within the stream castor serves ([cc89147](https://github.com/stupside/castor/commit/cc891475be59151d7c71e9a9fbdc34a73c6d7b30))
* **rank:** rank links by the language of their sound first ([b833922](https://github.com/stupside/castor/commit/b8339222c015668b5c79f1e686f0d0d175b5a757))


### Bug Fixes

* **cast:** count what the encoders made where they read the buffer ([30bc249](https://github.com/stupside/castor/commit/30bc249c225cede7f52079dc0b2a7bc2fe41acd7))
* **dlna:** drop Samsung's sec:CaptionInfoEx ([3e8b521](https://github.com/stupside/castor/commit/3e8b521b5847a9ccff3416a88472edfb9e651f32))
* **execute:** keep every failure an attempt reports ([8f7f9ee](https://github.com/stupside/castor/commit/8f7f9eedd505e793dc5fc51ce2ac753cb61b8f85))
* **probe:** weigh each audio track on its own bitrate ([fd3a603](https://github.com/stupside/castor/commit/fd3a60372894bbb9cd3caa4bd606939c44019c13))
* **stream:** keep a paused device's connection open ([931677f](https://github.com/stupside/castor/commit/931677f34010b4ef09542bad939159b5fd77ffb7))


### Refactors

* **device:** carry a located device through whole ([2adc65e](https://github.com/stupside/castor/commit/2adc65ed34b17e2876a25f5232351fc3012c6be7))
* **output:** answer segment requests through the opening ([5af01c1](https://github.com/stupside/castor/commit/5af01c1b0d3adae3074a4b35be8bad2975f74ff3))
* run every state machine through one typed machine ([047076b](https://github.com/stupside/castor/commit/047076b4647e5f3814eddc3068bd923940fa7cd9))

## [2.3.0](https://github.com/stupside/castor/compare/v2.2.0...v2.3.0) (2026-10-22)


### Features

* **release:** give the npm launcher search keywords ([#77](https://github.com/stupside/castor/issues/77)) ([c0dc517](https://github.com/stupside/castor/commit/c0dc5177ff023cb60ddae90e73635dfcfd6aea18))


### Documentation

* **readme:** add an npm version badge ([1711a67](https://github.com/stupside/castor/commit/1711a67ce42008951d6e8b6224055809d66e4312))

## [2.2.0](https://github.com/stupside/castor/compare/v2.1.0...v2.2.0) (2026-10-22)


### Features

* **release:** ship the project docs in every npm package ([34ff4d9](https://github.com/stupside/castor/commit/34ff4d9f1e250fdbf8985d9bc2b0cb719fb0039b))


### Bug Fixes

* **media:** read HLS MIME aliases and report Stop as stopped ([#74](https://github.com/stupside/castor/issues/74)) ([56ac869](https://github.com/stupside/castor/commit/56ac86927476f22ae8321fa285e8bc3dcf9f4313))

## [2.1.0](https://github.com/stupside/castor/compare/v2.0.0...v2.1.0) (2026-10-22)


### Features

* **release:** publish the cli to npm through trusted publishing ([aa2510c](https://github.com/stupside/castor/commit/aa2510cbe60d1e67e25ee82fcf7003b7401e829e))
* **telemetry:** namespace OTel names and make logs say why ([e993388](https://github.com/stupside/castor/commit/e99338836b278be2e5708265e8ebd35d1f753605))
* **telemetry:** record state machines as one span per state ([7aaf50b](https://github.com/stupside/castor/commit/7aaf50beefbdda90a746a154eac86fd9e5c924e3))
* **telemetry:** second-scale duration buckets, semconv 1.43 and service version ([217f29d](https://github.com/stupside/castor/commit/217f29d4d6674dd5de7aefbc81a50a1812c6768c))


### Bug Fixes

* **codec:** weigh a video encode above an audio one when picking a format ([d466da9](https://github.com/stupside/castor/commit/d466da905b02e161b51f726d0d8f28d1cee9985a))
* **release:** restore postflight_steps in the brew cask ([#73](https://github.com/stupside/castor/issues/73)) ([3d022c0](https://github.com/stupside/castor/commit/3d022c03a62ffa732d60de498c4718a11bfcb3e9))


### Refactors

* **release:** give brew its own job and run both channels after publish ([0b8d943](https://github.com/stupside/castor/commit/0b8d943d4c62a768e26299561dcd74c2df07ddbb))


### Documentation

* **readme:** lead the quick start with brew, npm and a source build ([7869786](https://github.com/stupside/castor/commit/7869786ce73e3b66e2b2425c9a0bee7bc14796d6))
* **telemetry:** add a provisioned Grafana dashboard and the local collector recipe ([0a24a99](https://github.com/stupside/castor/commit/0a24a99b221ea9fb29c4a64ef0ab307ea5a9fcc4))

## [2.0.0](https://github.com/stupside/castor/compare/v1.9.0...v2.0.0) (2026-10-21)


### ⚠ BREAKING CHANGES

* Castor 1.x configuration must be migrated to the cast and servers sections. See the [1.x → 2.0 migration guide](https://github.com/stupside/castor/blob/main/migrations/1.x-to-2.0.md).

### Features

* **api:** drive a castor server for the renderers on the client's network ([b4f6349](https://github.com/stupside/castor/commit/b4f6349906fdc99fc7d471229726a998062fd9a0))
* **api:** hold every message to the contract both ways, with protovalidate and CEL rules ([0f2a520](https://github.com/stupside/castor/commit/0f2a5203e24ec629f528593e4182f7d1cb6807f4))
* **api:** log the address of the device a client lends, which the contract sends for that ([4205f3e](https://github.com/stupside/castor/commit/4205f3ee2c20d0838bcb6d2638a673ce91d09537))
* **api:** make the server the media server, which TVs fetch from and which outlives its client ([f9aabf6](https://github.com/stupside/castor/commit/f9aabf6e4524555fb7bba06c9574fce0f18b95df))
* **api:** serve casts behind the contract, driving renderers only through a client ([e48dd4b](https://github.com/stupside/castor/commit/e48dd4b75b2752f53422495bbec1edb2e8525384))
* **api:** state the cast contract in protobuf, generated with buf for Connect ([3d3bf60](https://github.com/stupside/castor/commit/3d3bf60dfe5d706edcfd6a135d4ac6e73bc95e78))
* **app:** add the web client ([e295db7](https://github.com/stupside/castor/commit/e295db7772fc0904dbcc643f3941617dd503a57c))
* **app:** expose manual targets and per-cast playback options ([5f91b27](https://github.com/stupside/castor/commit/5f91b279c8b525d481aee8a5f786cd8e6e57a716))
* **cast:** negotiate subtitle delivery and own backend lifecycles ([9b5714c](https://github.com/stupside/castor/commit/9b5714c39a0994c6a16401cd9203aaba93ef2ecf))
* **cast:** pass a source's HLS captions to the device and play the audio language asked ([893c449](https://github.com/stupside/castor/commit/893c4496f22252c6b3bbbc7310e4323b82dab518))
* **cast:** resolve a device by id and refuse an ambiguous name ([13f6abb](https://github.com/stupside/castor/commit/13f6abb0bdf3031647922628b85914fc39bc92f3))
* **cast:** start a device once the read holds thirty seconds ([7966a51](https://github.com/stupside/castor/commit/7966a516af63b8cf13ffc12e1809a563ff431814))
* **cast:** tell a Turns port each attempt and revision a cast takes ([08de916](https://github.com/stupside/castor/commit/08de916e26457a4f8f219f330fdde1ac8022b452))
* **cli:** also write log lines to castor.log in the user cache directory ([e29bb19](https://github.com/stupside/castor/commit/e29bb19d8e103d38cfafb5c1b148de2835f155bc))
* **cli:** compose the scraping service ([20dda9d](https://github.com/stupside/castor/commit/20dda9db2101ed7580233e95d713c1cc0b474d91))
* **cli:** split castor api-server from castor media-server ([8e70bc8](https://github.com/stupside/castor/commit/8e70bc86a7f7737c51797fce5d02e618974c78fa))
* **cmd:** cast through the API, served in process or by castor api server ([6eec870](https://github.com/stupside/castor/commit/6eec8706629896389b67b2905184e0c533a1aedd))
* **cmd:** hold the client's log lines back while a screen is up, and write them after ([e0a7035](https://github.com/stupside/castor/commit/e0a7035decc611e870fbd0696e58a4d7973a6734))
* **cmd:** show a cast's warnings without --debug, and the embedded engine's own lines with it ([f8459af](https://github.com/stupside/castor/commit/f8459af3499b62c06019aa7f837034e8ab2735f2))
* **config:** allow custom FFmpeg tool paths ([6c3893a](https://github.com/stupside/castor/commit/6c3893a697eccf0c09c3bfb1a7a7bb38be7bebeb))
* **config:** refuse a subtitle language that is neither a BCP-47 tag nor auto ([a7aa3c2](https://github.com/stupside/castor/commit/a7aa3c2c42a5571ac45e5d590b504ecb93e89ca6))
* **device:** pause and resume the lent device ([a6424cd](https://github.com/stupside/castor/commit/a6424cd503732353fe147ea7b38e6981b9089d77))
* **docker:** run media-server and api-server as separate compose services ([2f6570d](https://github.com/stupside/castor/commit/2f6570d33ad838c141e62767a4e449ae3231e1c5))
* **docker:** run the scraping service ([acc5583](https://github.com/stupside/castor/commit/acc55839663a32265be9d68b2b4d22a971742661))
* **ffmpeg:** use private named pipes for Windows side outputs ([17f19cb](https://github.com/stupside/castor/commit/17f19cb70af5f76b7238be2359bab778fe412df6))
* **health:** hold a device its read falls behind instead of letting it run dry ([8e773d0](https://github.com/stupside/castor/commit/8e773d07aa31a771f3b54c2a5dd1ad5e4f51d69c))
* **health:** start a cast on a short cushion and judge it by its whole fill ([0aa60a1](https://github.com/stupside/castor/commit/0aa60a12fce22e12b0c2236d16d7350ef534c870))
* **log:** export logs over OTLP and tag every line with its cast id ([ddb01fe](https://github.com/stupside/castor/commit/ddb01fea15866c76779cc220bcd1a685bd96d133))
* **picker:** quit on q at once, without a confirmation dialog ([deeeed3](https://github.com/stupside/castor/commit/deeeed30a32cb20387ec9d4c8d4becafb15d20e1))
* **scraping:** add the resolver service ([ee64efc](https://github.com/stupside/castor/commit/ee64efcbc30eed4a01816a38d6f68f3f3ea8a161))
* **scraping:** improve player and iframe stream discovery ([eaa390e](https://github.com/stupside/castor/commit/eaa390e9753ccf64335386782cabf8c255761e94))
* show selected media details on playback devices ([c8e2666](https://github.com/stupside/castor/commit/c8e2666cbf6281cd12526a0a1f8426f3a606a2d6))
* **source:** read HLS segments ahead of ffmpeg, several at once ([eccd52b](https://github.com/stupside/castor/commit/eccd52b8a416095204722377239977cf93a39870))
* **source:** unwrap PNG segments for inspection and playback ([d005fc9](https://github.com/stupside/castor/commit/d005fc95c3825887ebb342b6614da1066e6a419b)), closes [#68](https://github.com/stupside/castor/issues/68)


### Bug Fixes

* **api:** bound concurrent device commands ([5fc20e4](https://github.com/stupside/castor/commit/5fc20e438bdbc219e8a2f91bb8a1af6c67b9cbf2))
* **api:** cancel target discovery and protect cast snapshots ([a5322d7](https://github.com/stupside/castor/commit/a5322d7f94af1f1846995eb246edd8a19200fa9a))
* **api:** cancel watch log forwarding ([ddab5e3](https://github.com/stupside/castor/commit/ddab5e3909954516d5801eea3d8d972dd4176db7))
* **api:** end a cast at once when it needs a device whose client has left ([5933d52](https://github.com/stupside/castor/commit/5933d5268d1696d5f272ab710e0e2cac3a8e52ab))
* **api:** give castor api server's shutdown its grace before it exits ([1d53b0f](https://github.com/stupside/castor/commit/1d53b0fa9e7040655c21a8e41579a12cdec50ee2))
* **api:** leave a cancelled extraction or ranking to connect's own code ([01edb63](https://github.com/stupside/castor/commit/01edb63d0eafa1685f701651ccdd191fb56e7f82))
* **api:** let only http and https links reach the server's browser and readers ([5784083](https://github.com/stupside/castor/commit/57840832889fc539a38c5048c2aa3aa580ba6f5f))
* **api:** refuse a cast that leaves its delivery unstated ([d8a31d2](https://github.com/stupside/castor/commit/d8a31d2421ce2065d7a9d669dbad33cae8e2bf9e))
* **api:** refuse a device that answers connect without its capabilities ([889556c](https://github.com/stupside/castor/commit/889556cc8e8feedc67ec8ed3ee1abcf11af444ca))
* **api:** reject reused device command IDs ([49aa56a](https://github.com/stupside/castor/commit/49aa56a3006649d1a8969227f7b2ef5db89617f3))
* **api:** send on the Drive stream from its handler alone, each send bounded by its call ([2133f21](https://github.com/stupside/castor/commit/2133f215ac676e719a4819cf0d79e2bf9bff0e7d))
* **api:** stop relaying a delivery's port once its listener closes ([357531d](https://github.com/stupside/castor/commit/357531d5764e19b717aab7262556a01f24c754e8))
* **app:** authorize server actions and propagate telemetry ([01e68ee](https://github.com/stupside/castor/commit/01e68ee832470fc325d7161c288a234102999a27))
* **app:** isolate watch credentials and cancel upstream streams ([5b301ab](https://github.com/stupside/castor/commit/5b301ab9ac48855e8ec5caf4909f29be78bfc599))
* **app:** model cast watch outcomes as exclusive states ([68d8e84](https://github.com/stupside/castor/commit/68d8e8428d8f001ba48adad731fd50d8cd8c4dce))
* **app:** recover device discovery and make cast controls resilient ([b1bfb98](https://github.com/stupside/castor/commit/b1bfb9866f5c6005e5517938be2990b3daf61b7b))
* avoid VideoToolbox SEI failure on re-encode ([83fd6f3](https://github.com/stupside/castor/commit/83fd6f3203587f60423251b7d35c1996ed9d89d1))
* **cast:** blame a delivery silent over castor's proven buffer on the delivery, not the source ([d0f7c1d](https://github.com/stupside/castor/commit/d0f7c1d628862ce45461a1a09d98c7641c6565c2))
* **cast:** end a playing cast whose renderer has had nothing to play for the stall window ([3cba9ed](https://github.com/stupside/castor/commit/3cba9edc79c215cad59c43750d7b1d263133f5b0))
* **cast:** fail a cast whose device ran out of media before the read finished ([26612aa](https://github.com/stupside/castor/commit/26612aa4bb022a668670573ff0504289447abd94))
* **cast:** give up on a delivery whose producer never writes its first artifact ([39b21cf](https://github.com/stupside/castor/commit/39b21cfa8540dbf3eb893ddcfecb967e4d1464e0))
* **cast:** hear sound where the source declares or requires it, and say when subtitles are skipped ([c642d18](https://github.com/stupside/castor/commit/c642d1883234e3152aa9ded0fbeec3cc5b8f1206))
* **cast:** honor ordered playback language preferences ([d3d7ba0](https://github.com/stupside/castor/commit/d3d7ba0adb0d9481e785e856a25f12fead190c25))
* **cast:** join the source read before teardown releases what it reads from ([c28b2d1](https://github.com/stupside/castor/commit/c28b2d1d3b0c621ac3d69090652e2d44cbc574ca))
* **cast:** judge a producer's growth against playback pace, not since the cast began ([01d034b](https://github.com/stupside/castor/commit/01d034b9b1ace0acba4ee0c8974699abf577aae1))
* **cast:** log a failed lighter rendition by the link castor read, not the rung's missing URL ([14fd3b7](https://github.com/stupside/castor/commit/14fd3b7af9a388fdc3659f0e184ce748dc1cfb81))
* **cast:** move to the next link when castor cannot read a timeline it follows ([c61962c](https://github.com/stupside/castor/commit/c61962cbb8c907d1dec6358b767a6fb2e4fd7f7c))
* **cast:** name a device that ran dry starved ([286f0b8](https://github.com/stupside/castor/commit/286f0b8e30398f5cfc460eba0072456e466385f0))
* **cast:** name why a device refused, and drop the prose behind it ([173d094](https://github.com/stupside/castor/commit/173d0944110b8bcd983f21addc9fbedd585536e2))
* **cast:** serve instead only when the renderer was handed the source ([c771bdf](https://github.com/stupside/castor/commit/c771bdf12ae5ad33013727c8179228ac87230927))
* **cast:** transcribe only a read sure to carry sound ([0cd56dd](https://github.com/stupside/castor/commit/0cd56dddbe170435425a873d1028659e88358067))
* **cast:** validate served media and measure HLS renditions ([5aa144d](https://github.com/stupside/castor/commit/5aa144dcd83780571cbd892bcd21a34e63e6fdaf))
* **chromecast:** cancel blocked writes ([1821014](https://github.com/stupside/castor/commit/18210147523b7e326e3be9bc8d0d2fd38387b5f3))
* **chromecast:** end the cast as gone when the Cast connection drops ([79fa899](https://github.com/stupside/castor/commit/79fa899ec64ec2bd1998aa0be1c7e74f80572f7d))
* **chromecast:** match LOAD status to the requested stream ([6d4f823](https://github.com/stupside/castor/commit/6d4f8230b47120f178b6c4c9d7aa2ef57e6f1f1d))
* **chromecast:** reject LOAD replies without media status ([e15ef25](https://github.com/stupside/castor/commit/e15ef2565a80d7c99202d63e76407de43e7bbb6d))
* **ci:** restore release PR checks ([25571b5](https://github.com/stupside/castor/commit/25571b5a715d8cafc4da58e97d9e3870bdf008d7))
* **ci:** update Staticcheck for the Go toolchain ([43b9cdd](https://github.com/stupside/castor/commit/43b9cdd2cec334ea85c4d30c8045cba064605436))
* **client:** leave the drive when an answer to the server is lost ([6691044](https://github.com/stupside/castor/commit/66910441e9cba8b729ca12a23135f0d2163c6190))
* **client:** lend the LAN only the server's relay route, never its API ([4929538](https://github.com/stupside/castor/commit/4929538b032701fd63d4697c4b634008d4f69d69))
* **client:** open the LAN relay for the first play that needs one, never to close it ([eebaff4](https://github.com/stupside/castor/commit/eebaff464055dc3234c62b3a7e55b30a8c98d519))
* **cli:** isolate genre drafts and discard stale browse results ([359a161](https://github.com/stupside/castor/commit/359a1618448dfd38a5ae8d1a917f621ead1d7c68))
* **cli:** keep forwarding buffered logs ([b2ce63b](https://github.com/stupside/castor/commit/b2ce63b0b988968bd718617878a355879d0301fa))
* **cli:** load only configuration needed by each cast action ([ecef142](https://github.com/stupside/castor/commit/ecef142022e5ba0b821ddaefe44b13c0ea438d0e))
* **cli:** preserve grouped log redaction while holding output ([37f1ff1](https://github.com/stupside/castor/commit/37f1ff18343a093d09b8ada6fa6a358167bebd75))
* **cli:** refuse to start when the log file cannot be written ([eab1c61](https://github.com/stupside/castor/commit/eab1c614050ee340dec0ddc0311c32747a425aec))
* **cli:** require cast arguments and preserve configured scan endpoints ([805f977](https://github.com/stupside/castor/commit/805f977b7e0c8fd63760a42996416891e8b98436))
* **cli:** stop casts when their status watch breaks ([666ffe4](https://github.com/stupside/castor/commit/666ffe403ea60de00fb3765529deb715d0956b9c))
* **cli:** stop q quitting the drilldown and tidy the browse loop ([a7ce7c2](https://github.com/stupside/castor/commit/a7ce7c27c37e3c052bae9d1900df3238bc446763))
* **cmd:** stop a cast only on Ctrl+C, not when its watch ends ([26c42f3](https://github.com/stupside/castor/commit/26c42f3ff2ba475d274e14a121e7ece05ada3bd5))
* **cmd:** stop the cast and release the drive whatever ended its watch ([13f97f2](https://github.com/stupside/castor/commit/13f97f207e5aada69451ad7e0f632804ad88ee51))
* **cmd:** take an episode's season and number as unsigned, not wrapped from negatives ([5dde342](https://github.com/stupside/castor/commit/5dde34269c5bb4b7317ee508fdf3ceebf496cd48))
* **config:** reject unknown keys in owned sections ([bad50e1](https://github.com/stupside/castor/commit/bad50e17a090621b358d3915a6ad260290e9f947))
* **config:** report unreadable files ([8a33e26](https://github.com/stupside/castor/commit/8a33e2622e8b606d3bdbd26185b1f4af2538a0e1))
* correct HasVideo doc comment for lint ([d0cc2f0](https://github.com/stupside/castor/commit/d0cc2f0b9d5e54a3edf814819d23c125201dd444))
* **dash:** bound timeline repeats by availability and period end ([9a1806a](https://github.com/stupside/castor/commit/9a1806af1f6ba08bb0fd424ecd43a088e6fe834d))
* **dash:** never give the last indexed segment a negative length ([5faa050](https://github.com/stupside/castor/commit/5faa05032eae470a126a7890383914d73f28539a))
* **deps:** bump golang.org/x/net to v0.60.0 ([674a355](https://github.com/stupside/castor/commit/674a3552c45fd8ff4eaf960675db1bcaaeade078))
* **device:** echo what the device advertises and notice when it stops ([4858511](https://github.com/stupside/castor/commit/4858511611f52e133e14b1caaf7f67633b76fa8f))
* **device:** judge a renderer gone by how long it went unanswered, not how many polls failed ([56ceb1c](https://github.com/stupside/castor/commit/56ceb1c4205f072921c1a92dfe47b6784ecadac5))
* **device:** preserve poll cancellation ([d42e3ff](https://github.com/stupside/castor/commit/d42e3ff97d8f369316b71bac7c0577fb29a2216d))
* **devices:** bound device connections by the network timeout ([7acfb4b](https://github.com/stupside/castor/commit/7acfb4bb21865b24d85edfe90a1625459887f2cd))
* **dlna:** bound pinned SSDP searches ([423c4ce](https://github.com/stupside/castor/commit/423c4ce0806d206592e763fa657b8092b77e0372))
* **dlna:** cancel pending discovery ([946842a](https://github.com/stupside/castor/commit/946842aa08fdc902358b4f303377da732e76dcdb))
* **dlna:** confirm playback after a timed-out Play request ([eaefa19](https://github.com/stupside/castor/commit/eaefa19d130c7c0ca9d17f483075f05b9ddce3ff)), closes [#68](https://github.com/stupside/castor/issues/68)
* **dlna:** deduplicate advertised playback capabilities ([9711efd](https://github.com/stupside/castor/commit/9711efd6d1221109f51b90a1c5408a962c74c17a))
* **dlna:** retain conservative playback when capabilities are unavailable ([570ce08](https://github.com/stupside/castor/commit/570ce089f5c1509d1a16b5473adab1dbc3d414bd))
* **docker:** use host networking for LAN discovery and media delivery ([33f5577](https://github.com/stupside/castor/commit/33f55776a55222da034d3b2cc7fb8f6bd5a58b70))
* **extract:** bound each page and the snapshots taken of it ([f7391be](https://github.com/stupside/castor/commit/f7391be1d5e901d7d8ce0782b820a270b0d8c971))
* **ffmpeg:** count a kill as castor's only while ffmpeg is still running ([3861fde](https://github.com/stupside/castor/commit/3861fde2d678bb3e0605add11da1ee584c7ab663))
* **ffmpeg:** detect HLS demux I/O errors as incomplete reads ([60d1a6a](https://github.com/stupside/castor/commit/60d1a6a72c519864005b6ea57a63123cd60643f2))
* **ffmpeg:** limit input protocols to the network ones a source is read over ([409d4b7](https://github.com/stupside/castor/commit/409d4b7dc0d4dfd7eef1d06b19df0e0b61baf6c5))
* **ffmpeg:** tell castor's own kill from a failure on Windows ([4ba63d6](https://github.com/stupside/castor/commit/4ba63d66a2f4b76aeffaa957346bd1287c0992cd))
* **follow:** answer a segment whose origin broke before its first byte with a bad gateway ([89227ae](https://github.com/stupside/castor/commit/89227ae64353bf6d44e7fdcbe0d2a55e5045213c))
* **follow:** let an empty first window leave the repackaging choice open ([8edd6ef](https://github.com/stupside/castor/commit/8edd6ef45f7b4ef035680da7490632c6c3f7960c))
* **follow:** read a timeline's first window again after a passing failure ([1ba319c](https://github.com/stupside/castor/commit/1ba319c50be49c22e2c3fd4eb2acf476440de197))
* **health:** describe stalled reads accurately ([9fdb890](https://github.com/stupside/castor/commit/9fdb890a1071d3a695f158a29f0bbdfd3dc40218))
* **hls:** accept short hexadecimal AES initialization vectors ([cf6e2f0](https://github.com/stupside/castor/commit/cf6e2f0c9889c2dce942f859055b779d41d8f65c))
* **hls:** honor receiver segment envelope capabilities ([c3ea12d](https://github.com/stupside/castor/commit/c3ea12d1a49b760ca1049253408489aeada6d944))
* **hls:** open each segment on its own connection ([1aff98c](https://github.com/stupside/castor/commit/1aff98c798f60195fa74873c1b0a2945675d54aa))
* **hls:** read an init BYTERANGE without an offset from the first byte ([2bb368f](https://github.com/stupside/castor/commit/2bb368f13b973c340fccfa5d5ea95a060174acfa))
* **hls:** relay original fragments when no repackager is available ([99d45ea](https://github.com/stupside/castor/commit/99d45eacdbfc70d3b1ce25a0a8a67e01d65020af))
* **hls:** release cancelled callers waiting for shared resources ([9684094](https://github.com/stupside/castor/commit/968409467c48045f71416e55e6ef8f1fb506c910))
* **hls:** restore direct playback for ordinary segments ([eb4ab78](https://github.com/stupside/castor/commit/eb4ab78393a6892c740c6026914519f75265134b))
* **hls:** retain settled renditions and reject protected companion audio ([9a4a1ce](https://github.com/stupside/castor/commit/9a4a1cecf720335c95d1006e0cbbeae9f37cdc4e))
* **hls:** send framed responses to ffmpeg readers ([f4e2e06](https://github.com/stupside/castor/commit/f4e2e069cc5d8471577fae4373d9efafb0193698))
* **log:** stop logging the healthy watch gate and ffmpeg's routine lines ([8faae55](https://github.com/stupside/castor/commit/8faae55519ab291b8626d9eb9c6a3d0f08a0ee16))
* **media:** enforce segment write deadlines and count delivered bytes ([f60b8f7](https://github.com/stupside/castor/commit/f60b8f78beee012f45144b0a9c2c9a46e366bd59))
* **media:** play audio-only streams without a video encoder ([fb27dcd](https://github.com/stupside/castor/commit/fb27dcda918ab8b9876f6416ce0dd5d43c0c2c60))
* **media:** respect advertised audio channel limits ([c693e54](https://github.com/stupside/castor/commit/c693e54d155dc81e52009834e59799b6c6219c74))
* **mediaserver:** bound origin document reads and drain a stalled progress feed ([21aea51](https://github.com/stupside/castor/commit/21aea51709a5930f444ff1699ba477bbb91417dc))
* **media:** support audio-only handoff and absent tracks ([2309ff0](https://github.com/stupside/castor/commit/2309ff0585a2e5d6200e267cba238dc060ecdf89))
* **media:** try another delivery when preferred encoding is unavailable ([a38c523](https://github.com/stupside/castor/commit/a38c523647e5f76674c4deb7289436f743526803))
* **probe:** read pixel component depth without confusing format layout ([dbb7249](https://github.com/stupside/castor/commit/dbb724973599e87ed8ff3dffc35425318d60e910))
* **rank:** admit a short stream as a last resort ([9524ca1](https://github.com/stupside/castor/commit/9524ca1ecdc60819e909b267743846f20f5f473f))
* **replay:** keep credentialed stream paths distinct through recovery ([fc3e559](https://github.com/stupside/castor/commit/fc3e5599f029f233caf82b430e1a424483f8835f))
* restore discover toggle and separate test environment ([bd5826b](https://github.com/stupside/castor/commit/bd5826b05039cec0c6c2c7deabed8128231b8db8))
* **roku:** refuse unsupported containers ([9179dc7](https://github.com/stupside/castor/commit/9179dc78ec9c3c2885fb8d05e109f575c4999c7b))
* **roku:** reject malformed app lists ([3483fb4](https://github.com/stupside/castor/commit/3483fb40cd99f6581c2cd9d13b3837360061ef31))
* **roku:** reserve discovery time for device names ([ac2e29b](https://github.com/stupside/castor/commit/ac2e29b325a72aad55a303430e4d06582f660220))
* **roku:** validate app lists and support IPv6 endpoints ([8a1472f](https://github.com/stupside/castor/commit/8a1472faedb9127e6dc894bbef59529af716ec3c))
* **rpc:** validate requests and downstream responses at service edges ([c4d056f](https://github.com/stupside/castor/commit/c4d056f78670b742ab5e424a65e75137af09c91b))
* **scraping:** bound browser capture and preserve redirect credentials ([8263017](https://github.com/stupside/castor/commit/8263017212db59b54f1fce79e8c30e5840b3e517))
* **scraping:** parse bounded manifest evidence and inherited DASH URLs ([26f27d4](https://github.com/stupside/castor/commit/26f27d4907a2296237b5d2ed7436ffa3ebbeae06))
* **scraping:** preserve resolver cancellation status codes ([b2233cf](https://github.com/stupside/castor/commit/b2233cf32a1660db863b9975db14d992b6393c88))
* **scraping:** use backward capture iteration for go fix ([37c3a85](https://github.com/stupside/castor/commit/37c3a85ae3a68af17dcb14f884459e7232cec7ad))
* **source:** follow re-signed segments once and bound what is buffered ([e55ae42](https://github.com/stupside/castor/commit/e55ae42b77b55899b52ee5ae24af10c3aafec2c5))
* **source:** preserve cancellation during stream ranking ([d8bd752](https://github.com/stupside/castor/commit/d8bd7529574f172df2046714114e605290f5ee43))
* **source:** preserve unresolved playlist failures through completion ([a28a726](https://github.com/stupside/castor/commit/a28a72635018ea4e843190ad6861f7050acfac1e)), closes [#68](https://github.com/stupside/castor/issues/68)
* **source:** report fallback from selected audio track ([a27cf0d](https://github.com/stupside/castor/commit/a27cf0dbf3cc272c3264f7042c1102a18f5bb45c))
* **source:** retain declared codec levels for decoder limits ([b0d08e9](https://github.com/stupside/castor/commit/b0d08e90e78ac4967b7423f1c44c31ecbf3ff387))
* **source:** validate media ranges and abort truncated segment responses ([694e7b9](https://github.com/stupside/castor/commit/694e7b98093a837ba6a881f3d0d664077e36edb3))
* **streaming:** follow production for open byte-zero live ranges ([e5456f1](https://github.com/stupside/castor/commit/e5456f1ff4ad2c69525ef5bce98ca0693f2cace0)), closes [#68](https://github.com/stupside/castor/issues/68)
* **subtitles:** ask for a language in whisper's own codes ([3535589](https://github.com/stupside/castor/commit/353558928bbd586089041b4aff5ca35ccbfe1416))
* **subtitles:** select multilingual models and cancel transcription safely ([656bbe2](https://github.com/stupside/castor/commit/656bbe2b62a1adf7824c8c73d6eb90b3e7c67961))
* **timeline:** count a seam in the discontinuity sequence when its tag scrolls off ([467513b](https://github.com/stupside/castor/commit/467513bfa859802794e9ca5230bda7760125d769))
* **timeline:** never republish a segment a lagging edge lists again, however long ago it was trimmed ([4c7b729](https://github.com/stupside/castor/commit/4c7b72976ef178bc9309d51e51d27db406b9f987))
* **tmdb:** honor proxy settings and dial timeouts ([4ef029f](https://github.com/stupside/castor/commit/4ef029ff9d405f7e6cc1c5532b6e85fe75267920))
* **transcode:** declare a seamed program's discontinuity threshold once, before its inputs ([a0808b2](https://github.com/stupside/castor/commit/a0808b2be39ac82eb4d9075bd981391a0fc274af))
* **transport:** drain work after listener failures and release startup ports ([ab17a37](https://github.com/stupside/castor/commit/ab17a37961b0caf533027adb69a1a4fc976e7b3a))
* **transport:** keep bearer credentials on the configured origin ([037bbdc](https://github.com/stupside/castor/commit/037bbdc809a3c1da766a95777bc0d6cd460eabbc))
* **whisper:** verify downloaded models against pinned SHA-256 ([ccd981d](https://github.com/stupside/castor/commit/ccd981d62aad7df8b6ba269e215768411588418f))


### Performance

* **media:** avoid cloning probe data ([c55afc1](https://github.com/stupside/castor/commit/c55afc11a4a5a211cfc203893c1b631e3837e846))


### Refactors

* adopt newer standard library idioms ([8c16ddb](https://github.com/stupside/castor/commit/8c16ddb7acb986fd46c06f4233423eebc2067ab2))
* **api:** build a session's watchers with it, not on the first subscribe ([1733384](https://github.com/stupside/castor/commit/1733384f0e89d0745f75e935132a76fd73ff28da))
* **api:** build the server relay's proxy once, reading the route's values per request ([3231f03](https://github.com/stupside/castor/commit/3231f035f1d73df28ca97a572c0c0c5101bd0f88))
* **api:** carry a stream's headers as one value each ([60506ed](https://github.com/stupside/castor/commit/60506eda207d7bc518ec0d24bf1f94af5b94b815))
* **api:** count in unsigned integers wherever nothing can be negative ([17b9c42](https://github.com/stupside/castor/commit/17b9c42b3c460ba6040329177fbc9900cbac0275))
* **api:** drop rules and comments the contract already states otherwise ([81acb5f](https://github.com/stupside/castor/commit/81acb5fbe04f227450f92cc1839c30d88ca1f0f0))
* **api:** hold a cast's lifecycle in a looplab/fsm machine ([11a4638](https://github.com/stupside/castor/commit/11a4638ec67c8077aecff43061db650afddcb459))
* **api:** hold to the contract what a client sends, and say less in its comments ([7922754](https://github.com/stupside/castor/commit/7922754c230a0c839a5d7e374353bea6af0b4d72))
* **api:** leave a watch's log level unset to ask for none ([1f35f2e](https://github.com/stupside/castor/commit/1f35f2efd58e5712c97b4ef7580aee5fccb1c20e))
* **api:** lend a cast one device, so its commands carry no handle ([0e8be23](https://github.com/stupside/castor/commit/0e8be239f313e1b54d7a014059caeeb2006caa62))
* **api:** lend a device with whether it fetches for itself, not a whole profile ([d417fac](https://github.com/stupside/castor/commit/d417facd146f0d257fed919c16b18418e1f9ec6d))
* **api:** name the cast RPCs Start and Stop, as every other RPC names its verb alone ([fd27212](https://github.com/stupside/castor/commit/fd272128d0139769e194fdb86126ab9e7a1791ff))
* **api:** name the device families after what they hold ([b74f196](https://github.com/stupside/castor/commit/b74f1967194f2be47f1b26c1a66d14f768d53488))
* **api:** own remote sessions and join device observers ([2628e52](https://github.com/stupside/castor/commit/2628e521eb639450626afe366d981407b3c0a01e))
* **api:** read a watch's end one way, and name every refusal the server makes ([e12281a](https://github.com/stupside/castor/commit/e12281ac4276f9e2a165d2b8b256cbf8a4e8e7a9))
* **api:** reduce a cast's status to its counters ([4e609c4](https://github.com/stupside/castor/commit/4e609c4c601f6bdc85be5166268ad3f06662a510))
* **api:** wait for a device for the undriven constant, not a field set to it everywhere ([47463f7](https://github.com/stupside/castor/commit/47463f73d3d05e7a20091a9f27ce76ce40c3012a))
* **app:** drop the unused casts slot ([1710e81](https://github.com/stupside/castor/commit/1710e818db97f08384a2d10704a1f8f2b96ba825))
* **app:** keep one cast submission path ([3a42330](https://github.com/stupside/castor/commit/3a42330fcb5964c6c564e34c6ac1dc2c9636edd8))
* **app:** query casts directly ([c4045f1](https://github.com/stupside/castor/commit/c4045f111344e07ed9278214084388ecd689e5fd))
* **app:** use one API transport ([770d402](https://github.com/stupside/castor/commit/770d4023d0cf3ab049fcb5f5788d6e6dbb7ab278))
* **browse:** read fields directly instead of through one-line accessors ([0015a6b](https://github.com/stupside/castor/commit/0015a6b90a94bc8580af2642ad841496456dbae3))
* **cast:** cast straight through attempt, and drop what only tests or nothing reached ([a7b5918](https://github.com/stupside/castor/commit/a7b5918c7900e946fdb29fdbd69ae4a8dc6db46e))
* **cast:** coordinate typed preparation and readiness stages ([05279b2](https://github.com/stupside/castor/commit/05279b2bad4ec6729f849bfdfaf6c4c5e4e44527))
* **cast:** declare one Listeners port, in deliver, and open every delivery through it ([6153550](https://github.com/stupside/castor/commit/6153550bbdba71337ec14cd177999f8833d414d0))
* **cast:** finish renaming read plans to fetch plans and candidates to streams ([0a4f93c](https://github.com/stupside/castor/commit/0a4f93c5fbbc8081aeb86f50731dc4d177a4ad1d))
* **cast:** fold single-file packages into their parents ([bac478c](https://github.com/stupside/castor/commit/bac478c858cfcd5494f2f6b3ea0aad5562284c26))
* **cast:** leave a slow source to the device ([dc584de](https://github.com/stupside/castor/commit/dc584de7a9f494b023920a4b63931be034536e7c))
* **cast:** name read and watch by what they decide: fetch and health ([4d78b0a](https://github.com/stupside/castor/commit/4d78b0a5a2570b6b68d468a5372506bbafde0301))
* **cast:** open deliveries through a Listeners port, under the cast's context ([6f4764c](https://github.com/stupside/castor/commit/6f4764c72ae5d8be7be80b7ce03fd6712196d402))
* **cast:** run an attempt on the values its steps return, and drop the indirection around it ([9418e0f](https://github.com/stupside/castor/commit/9418e0f63d007944e9ec6a1ce9fa5bcec816b205))
* **cast:** stand in a Turns nobody hears once, not a nil check at each turn ([f1e3a16](https://github.com/stupside/castor/commit/f1e3a16d5942b9046941bca94571ada397a608e3))
* **client:** leave the contract's rules to the server, and say plainly when it refuses ([462167a](https://github.com/stupside/castor/commit/462167a8cf2090d2b57d360def9c65f9fcb0623e))
* **client:** name the LAN address port Address, as one address it is ([f3874ea](https://github.com/stupside/castor/commit/f3874eac920574b66c2712446b60053f347f7b89))
* **cli:** name and group the castor command line ([95463fa](https://github.com/stupside/castor/commit/95463fa17076631785f83d3436cd7c9f001bcbb3))
* **cmd:** build the missing TMDB key error with errors.New, having nothing to format ([758372a](https://github.com/stupside/castor/commit/758372a08917291719b6746ecb53abec38628371))
* **cmd:** load config with a method, and inline the forwarders around it ([6fa2ee8](https://github.com/stupside/castor/commit/6fa2ee8f1f8c8afca9e4fc7cdb938d11ccda929d))
* **config:** connect through remote.url and serve as castor server, one section each ([0fb2839](https://github.com/stupside/castor/commit/0fb283926af0eecf9dd0ce646d741ca768ee1047))
* **config:** group service settings and reject unknown keys ([88cc8ea](https://github.com/stupside/castor/commit/88cc8ea7fdf4a880efd5de13d8873de24fcc1d26))
* **config:** identify a link with its cast's own resolver ([206865a](https://github.com/stupside/castor/commit/206865a1c8dfa80dfe55d7b6be7e8ddae93abf82))
* **config:** iterate struct fields with reflect iterator ([061725c](https://github.com/stupside/castor/commit/061725c28d59b6c6abf47cf429d4e3f9b3902884))
* **deliver:** open deliveries on their Opening, with what is written where passed alongside ([adf9f61](https://github.com/stupside/castor/commit/adf9f61a3dcf9d7770be6c6b0b0f63bc9b5d649b))
* **device:** drop what renderers and screens carried for nobody ([e8bea2b](https://github.com/stupside/castor/commit/e8bea2b69ffc27b381c888682ee1158ee4a6df21))
* **device:** hold constants every caller passed as parameters ([6a6ddad](https://github.com/stupside/castor/commit/6a6ddad593b61725150b4060daf40c8e9de8f93a))
* **device:** separate discovery from device control ([84eefac](https://github.com/stupside/castor/commit/84eefac9c817824fb63d73aec859fc31ef2134a4))
* drop the probing and extraction layers that held nothing ([3991e73](https://github.com/stupside/castor/commit/3991e73aca030f483539836ada7e869558e7cdcd))
* drop the standalone castor-api and castor-media binaries ([5c74b40](https://github.com/stupside/castor/commit/5c74b4013109cc640da4f956cd58a503a7856622))
* drop what media and subtitle carried for nobody ([6709ecc](https://github.com/stupside/castor/commit/6709ecc44848f60de794b6ec5a8f4cc6372bd18b))
* **e2e:** drop unused bookkeeping ([2af6c1f](https://github.com/stupside/castor/commit/2af6c1fba30c3151c8a83108d85901563d71a3cb))
* **execute:** call what an attempt keeps its files in a directory, not a one-field workspace ([68da4a9](https://github.com/stupside/castor/commit/68da4a9ece635fffec7b0689c0e54661ef39dda5))
* **extract:** drive the page and parallel extraction without single-use callbacks ([8a77d75](https://github.com/stupside/castor/commit/8a77d75f28ae02002150d222d6dd7da07fcc9c5d))
* **extract:** log what a page capture finds under the extraction's context ([53bc091](https://github.com/stupside/castor/commit/53bc091c99540569994e2a7aba1a66a7fa5aa12f))
* **ffmpeg:** centralize startup resource cleanup ([28d85db](https://github.com/stupside/castor/commit/28d85dba6b46272e90f85cdac8893aa9173c65e8))
* **ffmpeg:** use inherited pipes for Unix side outputs ([3ef689e](https://github.com/stupside/castor/commit/3ef689eb5cb29bb14c137fea5d79ede230743a9e))
* file each screen with what it picks: titles and devices ([27c3e62](https://github.com/stupside/castor/commit/27c3e62210f2acf3ea2ea2ed4d003f2159a50d2a))
* give the API server and the media server the same shape ([160ddb6](https://github.com/stupside/castor/commit/160ddb60eccc631e9584a87a97c944812c490a98))
* **hls:** centralize observed source compatibility ([2824043](https://github.com/stupside/castor/commit/2824043b3d0a48ac7da000c1dd9d0c06b0cbe054))
* **hls:** separate AES decryption from fetching and bound key reads ([ae57b52](https://github.com/stupside/castor/commit/ae57b52e631ff546e0582c0eb91b78fc5c993404))
* keep both servers' casts in one shared registry ([c7d478d](https://github.com/stupside/castor/commit/c7d478dcde91cf93ba744a4f30a77d791ac4e30c))
* make the TUI and the process plumbing part of the binaries ([77ce80e](https://github.com/stupside/castor/commit/77ce80e656cfd9493aff38c71d0466c55006b79a))
* **media:** bind probe evidence and preserve explicit tracks ([5897b74](https://github.com/stupside/castor/commit/5897b74e259098254db21b7127f95fd6cb96bfc6))
* **media:** collect a program's header names in one place ([ef39734](https://github.com/stupside/castor/commit/ef39734005606437b46c06936339c85a8659f107))
* **media:** contain cast lifecycles and publication ownership ([c55f264](https://github.com/stupside/castor/commit/c55f264e5cab97b01895ab0630bd66f4fb62b13e))
* **media:** drop extraction leftovers ([0788a14](https://github.com/stupside/castor/commit/0788a14052bc2f82225c978b75c860ad80f9c0b6))
* **media:** isolate segmented source decoding by format ([37a0826](https://github.com/stupside/castor/commit/37a08260dd6b72802f44ce6208cd0125c4d64579))
* **media:** name and group the ffmpeg, probe, media and subtitle tools ([ad6d943](https://github.com/stupside/castor/commit/ad6d943b61bda7d94809abb29ffc9a67f9b56ca7))
* **media:** name and group the source and extract packages ([6c68eb5](https://github.com/stupside/castor/commit/6c68eb5cec6cffcc3ffdf5b32ddb4d8a682f02d9))
* **media:** name the cast runtime after what it does ([ab2ff64](https://github.com/stupside/castor/commit/ab2ff6496c814820f114b13330b75fe12374db7b))
* **probe:** inline input tolerances ([066f1eb](https://github.com/stupside/castor/commit/066f1eb809e1c5ae7813d4cd31a44b6826113db5))
* **proto:** name subtitle preference branch for its policy ([af8c784](https://github.com/stupside/castor/commit/af8c784a78e0611c3342bbadf8f41ea6b9776563))
* **proto:** remove compatibility reservations and compact fields ([7a967cb](https://github.com/stupside/castor/commit/7a967cb24ef6d0e7cdc9f61c91ffe90d1482ab69))
* **proto:** type video support by codec ([7683110](https://github.com/stupside/castor/commit/7683110fd52da27edb731566664daba6f535e144))
* **rpc:** isolate playback contracts ([9bf0c3e](https://github.com/stupside/castor/commit/9bf0c3ee029aaae9cfdc2db5104fc97c60f037bb))
* **rpc:** split audio and video codecs ([75b4f24](https://github.com/stupside/castor/commit/75b4f243b1381d34372698326926973c580c661a))
* **rpc:** type device families ([0896152](https://github.com/stupside/castor/commit/0896152658b21797a9eb82c89c348207d28c21ed))
* **rpc:** type stream metadata ([68ba23d](https://github.com/stupside/castor/commit/68ba23d11d0ff45d64095b13cad4e382dc7d3bf0))
* **scraping:** emit generated candidates and keep document inspection private ([684f16f](https://github.com/stupside/castor/commit/684f16f70e19f8d2fee76843ffd637d0e6dae5b0))
* **screens:** move the browser, the picker and the logger to Charm v2 ([7b977e4](https://github.com/stupside/castor/commit/7b977e459c00328de0e7eb42fe092e94109b6f0c))
* **screens:** name the bar colours, draw every list with one delegate, ask the background once ([20b0c58](https://github.com/stupside/castor/commit/20b0c58a87f898f98b044ddb43f8f6ce3e246de1))
* **source:** call a found link a Stream, as everything that hands it on does ([aa29554](https://github.com/stupside/castor/commit/aa29554f8157fe04dc6611d292e0cc2717ead2bd))
* **source:** give each port only what its implementations use ([e7eef87](https://github.com/stupside/castor/commit/e7eef874021d2a21c83450e5a7c683322b130526))
* **source:** identify a link without a header nobody passes, and inline config's one-line helpers ([ceb8b49](https://github.com/stupside/castor/commit/ceb8b49308d57418ebd7c3a70414eb7e7f6b4d5d))
* split castor into sealed media server, API server and TUI tiers ([10224d5](https://github.com/stupside/castor/commit/10224d5bf322409c48b0ea029177b369209ce703))
* start both servers through transport.Listen and transport.Loopback ([5137b23](https://github.com/stupside/castor/commit/5137b23f2767cea8e72b058ad57b28e888b60241))
* **subtitle:** name subtitle.Word and ensure the VAD model directly ([c431374](https://github.com/stupside/castor/commit/c4313747b477971043c2258a248245f64b3e8e09))
* **subtitles:** encode transcription within enabled selection ([0ad24d0](https://github.com/stupside/castor/commit/0ad24d0f5aac26a54f9f5d942a297a524462b60d))
* **test:** simplify recovery doubles ([e3d7014](https://github.com/stupside/castor/commit/e3d70140ef5df3d4e55f9fc7c506c3e364f9c225))
* **tmdb:** read release dates directly ([06aa66c](https://github.com/stupside/castor/commit/06aa66c17ad1a3c658e7f5e444a0296b33d50169))
* **transcode:** use output tuning directly ([20e487a](https://github.com/stupside/castor/commit/20e487a94beefb335b526c42c751d853f16ddf11))
* **transport:** split serving and the token rule out of transport.go ([10bfe91](https://github.com/stupside/castor/commit/10bfe915326d452a0404035c5437b84658a20b7a))
* unexport what no other package reads ([9da3c09](https://github.com/stupside/castor/commit/9da3c09fc2bcbf16788040ea26252619ff621da9))


### Documentation

* condense architecture and show cooperating state machines ([9639305](https://github.com/stupside/castor/commit/9639305c57f2f020eb07af858b0c746d48eec871))
* **config:** say subtitle burn-in reaches DLNA only ([9f746f2](https://github.com/stupside/castor/commit/9f746f28798aee7152b74138d058d5c5988212ba))
* **container:** say what the package describes ([4f17f03](https://github.com/stupside/castor/commit/4f17f03532488b51f7c7211f71c78b04970db1a4))
* describe lifecycle ownership and shared media publications ([d0ac6e5](https://github.com/stupside/castor/commit/d0ac6e5375d8bdd58252df6dfdca1a8208740756))
* describe observed HLS handoff boundary ([11860b0](https://github.com/stupside/castor/commit/11860b020d6510c376a7dbd2b81ca0ddae6ab32f))
* explain format owned segmented source reading ([0675f36](https://github.com/stupside/castor/commit/0675f36e184511f517e4f2f87f0ed5bf42329adc))
* explain how castor works inside in ARCHITECTURE.md ([b8f9b8f](https://github.com/stupside/castor/commit/b8f9b8f0c1a6a776ff2c58b57afc080076392208))
* prepare Castor 2.0 migration ([#69](https://github.com/stupside/castor/issues/69)) ([75bf500](https://github.com/stupside/castor/commit/75bf5001f3ce9f941103897288349c4b3879e52b))
* **readme:** cover using castor, and leave its mechanics to ARCHITECTURE.md ([b7c3a9d](https://github.com/stupside/castor/commit/b7c3a9d775dd210dc30673a6c040d8271b13f947))
* rewrite ARCHITECTURE.md around tiers, topologies and boundaries ([d9a3235](https://github.com/stupside/castor/commit/d9a3235a52c938f6be5cac59467c4d59ca854ab6))
* say what the media server model does where comments and SECURITY.md still told the relay's ([4dafe9a](https://github.com/stupside/castor/commit/4dafe9a2c446a100537f3fa687bd5b9c8afd99a6))
* **security:** say castor serves plain HTTP and to terminate TLS in a proxy ([49394b6](https://github.com/stupside/castor/commit/49394b6999ecc66bdd0cacc0cc1fa00966d9ac9b))
* streamline setup and usage in README ([8edc2f6](https://github.com/stupside/castor/commit/8edc2f67ebde05552c6e6b309db4afc48bcb784f))
* tighten the readme, contributing and security guides ([d0c3e38](https://github.com/stupside/castor/commit/d0c3e38b5f10bfd41530824736610e6ccfdadc04))
* **transcode:** say the splice timestamp threshold holds for every input ([7ee3d01](https://github.com/stupside/castor/commit/7ee3d01decf04bfd4ce79aaa7f5bfc076581d3cd))
* trim the service guides ([bcc0ef3](https://github.com/stupside/castor/commit/bcc0ef371aa649ef57db2c8e4fd7daa369aeedff))


### Build System

* **app:** drop unused headless UI ([1db6f8e](https://github.com/stupside/castor/commit/1db6f8e376ec21e0af1698311ef4ef404e9b2d4a))
* **app:** validate the web app in CI and wire the Tilt environment ([b64ee08](https://github.com/stupside/castor/commit/b64ee0818533c7e2b336acd3ca76800934ec7930))
* **deps:** bump Go to 1.27.1 and the direct dependencies ([83ea245](https://github.com/stupside/castor/commit/83ea245d65ee711a3c6792f4a104236c38a0eb99))
* **deps:** bump mp4ff, koanf and teatest, and keep node_modules out of ./... ([a201352](https://github.com/stupside/castor/commit/a2013528898c330234f91d0f0c245c18a619bed4))
* **deps:** bump whisper.cpp to v1.9.4 ([a1f75e3](https://github.com/stupside/castor/commit/a1f75e38bbe81a4dbe5b326dc44ae3c7503fed42))
* **docker:** limit the build context ([c004c67](https://github.com/stupside/castor/commit/c004c67e0ecd508830a5045cbe2bc54c8c085deb))
* drop the tooling that did nothing ([b563df3](https://github.com/stupside/castor/commit/b563df3876a4a7711059e0b069a952a394ea8c1c))
* move to Go 1.27 and the latest dependencies ([f4056b8](https://github.com/stupside/castor/commit/f4056b8617b1eda524916a8927e413f4a778348d))
* **proto:** drop compatibility checks ([3d88d82](https://github.com/stupside/castor/commit/3d88d82495fcdca866ad6f3170f996a28d07d22d))
* **release:** rename the cask script to brew.sh ([e3151ed](https://github.com/stupside/castor/commit/e3151ed9de224e2ba67b0c5b3ca4c30810d22a38))


### Continuous Integration

* bump download-artifact, setup-node and upload-artifact ([becf454](https://github.com/stupside/castor/commit/becf454eefc42dc5bcfea67e662ad2ab1ad25db8))
* bump the action pins and lint tools, and gate on go fix ([fb187c8](https://github.com/stupside/castor/commit/fb187c8406f24ed6b2eb608f667da40742978b7f))
* check only first-party packages ([2e91984](https://github.com/stupside/castor/commit/2e91984a323b37d3fee45419e3cb3a36893b5b97))
* install ffmpeg 7.1 and keep go's download noise out of the deadcode gate ([3c491f1](https://github.com/stupside/castor/commit/3c491f169afadffef2e51a6a3f82ef156a467a9b))
* leave the e2e suite out of the test job ([44ac704](https://github.com/stupside/castor/commit/44ac704fc2d8a2efae427d0cb338c274d82cd128))
* lint the contract, refuse breaking changes to it, and check gen/ is current ([c6ddb87](https://github.com/stupside/castor/commit/c6ddb8730bbe1208acdb1330b7ce830081b30ca0))
* lint the sealed tiers, keep castor-api cgo-free, and release the three binaries ([a48242a](https://github.com/stupside/castor/commit/a48242a66e2bf1c0ecfb0d0862d1173d190af93b))
* **release:** publish only the castor binary ([7b3858b](https://github.com/stupside/castor/commit/7b3858b22f29689b2d698d38b784afac2c3bed16))
* run go fix -diff as the gate itself, so a failure shows its diff ([c2b8014](https://github.com/stupside/castor/commit/c2b8014cc7178d1c48d2fcdbdc4a99ebf6d84e45))
* run once per PR, with -race, and a valid cask stanza ([3807432](https://github.com/stupside/castor/commit/38074321c8abeb786eefc9d1dc23b8317332be7a))

## [1.9.0](https://github.com/stupside/castor/compare/v1.8.1...v1.9.0) (2026-09-22)


### Features

* **ffmpeg:** read a demuxed program as two inputs ([2333d0f](https://github.com/stupside/castor/commit/2333d0f3f027928be826115649fb7151e463e034))
* **media:** let one program span two renditions ([279407f](https://github.com/stupside/castor/commit/279407f795dd13f7a801207cf111e17bd60fe846))
* **release:** ship windows builds, and carry ffmpeg's side feeds over loopback ([#66](https://github.com/stupside/castor/issues/66)) ([5ffeb79](https://github.com/stupside/castor/commit/5ffeb7936199acba403feab2f2a411b32d650edf)), closes [#61](https://github.com/stupside/castor/issues/61)
* **resolve:** keep the chosen variant's audio rendition ([a70b814](https://github.com/stupside/castor/commit/a70b814c9e2300a3b95c7179000565c291682470))


### Bug Fixes

* **cast:** serve sources that need request headers ([#54](https://github.com/stupside/castor/issues/54)) ([f2fe1e1](https://github.com/stupside/castor/commit/f2fe1e11624150052b0d5cc0dad21c60ab9bde1c))
* **deps:** bump golang.org/x/mod v0.38.0 → v0.40.0 ([#62](https://github.com/stupside/castor/issues/62)) ([2cf0627](https://github.com/stupside/castor/commit/2cf0627f2e84bc7306217de82f2b212d09edcf3f))
* **release:** clear quarantine through the install steps homebrew now expects ([#65](https://github.com/stupside/castor/issues/65)) ([9a9b340](https://github.com/stupside/castor/commit/9a9b3408b13e7ce61b0c128702b892d622f1e8e9)), closes [#63](https://github.com/stupside/castor/issues/63)
* **resolve:** never cast a variant that carries no video ([6bb905e](https://github.com/stupside/castor/commit/6bb905e02997a163408763d85e89cf35c9103db1))


### Refactors

* **resolve:** decode HLS playlists with a spec parser ([e714185](https://github.com/stupside/castor/commit/e714185aaa29a6f7242c6e73d44d80ae5c19dfa8))

## [1.8.1](https://github.com/stupside/castor/compare/v1.8.0...v1.8.1) (2026-07-27)


### Bug Fixes

* **ffmpeg:** pass -nostats to the puller invocation ([5fb1650](https://github.com/stupside/castor/commit/5fb165033857fa7e15033150e952f31cbd233723))
* **resolve:** tiebreak equal-bandwidth candidates by height ([3a25c70](https://github.com/stupside/castor/commit/3a25c70173ec67c143e427a6fe72d6e43327e222))

## [1.8.0](https://github.com/stupside/castor/compare/v1.7.1...v1.8.0) (2026-07-27)


### Features

* add Roku cast target ([#50](https://github.com/stupside/castor/issues/50)) ([f109d47](https://github.com/stupside/castor/commit/f109d47c061ea9a2fe2bff31ab8885967fecfde9))
* **cast:** surround audio and compiler-isolated device strategies ([6434ba6](https://github.com/stupside/castor/commit/6434ba659b2cfb77e0003194dd129a83c20c77d8))
* **device:** connect by pinned host, skipping discovery ([dd876cd](https://github.com/stupside/castor/commit/dd876cde770c5501128d2b5b723cb79b6e1bd142)), closes [#24](https://github.com/stupside/castor/issues/24)
* **extract:** disable site isolation to capture cross-origin iframe requests ([bd32c0e](https://github.com/stupside/castor/commit/bd32c0e1d14257cda5aa6cd2d8e6f23aadb62901))


### Bug Fixes

* **cmd:** propagate picked device's type and host, not just name ([3af67b9](https://github.com/stupside/castor/commit/3af67b90e246f018ca424cf8a828d1c19cc90ace))
* **device:** derive each family's SelfFetch from its own selfFetches() ([857ac35](https://github.com/stupside/castor/commit/857ac354d6b92e3d6594da05bb946bd3fc13f0b8))
* **device:** retry DLNA SetAVTransportURI/Play through transient 705 Transport is locked ([6130364](https://github.com/stupside/castor/commit/61303645ae996b1148a60736ba542fc822c26566))
* **ffmpeg:** reject subtitle burn-in without a video encoder ([faf9e25](https://github.com/stupside/castor/commit/faf9e25f7f9d4567bed313f94c549d431b43a11d))
* **media:** normalize BitDepths nil-vs-empty handling to match Profiles ([42dde0b](https://github.com/stupside/castor/commit/42dde0bc812b449e3d9ddbdf199b1ee24c9d0674))


### Refactors

* **cast:** add SelfFetch renderer capability ([d9f9213](https://github.com/stupside/castor/commit/d9f92134e1787a9b630c5ab8eb5c062d0e492410))
* **cast:** capability-driven composition engine ([a7b3f07](https://github.com/stupside/castor/commit/a7b3f07fba7577dd599e737dd52f8ab74d4243fa))
* **cast:** tier renderers below shared building blocks ([2ff4fa8](https://github.com/stupside/castor/commit/2ff4fa8824cdc20c377a1a723eb7c187255b9b6d))
* **device:** dispatch renderer families through a strategy registry ([69d3798](https://github.com/stupside/castor/commit/69d37983f91dd352a030c29ca57c9c78d8c29fd1))
* type sentinel strings as named constants and enums ([b84a396](https://github.com/stupside/castor/commit/b84a3964427bac319bea3e0105a1c4d01b6d3522))


### Documentation

* document how to verify the image SBOM and provenance ([c675665](https://github.com/stupside/castor/commit/c6756652e48078192aeec1a02b088dea9e625fd6))
* document pinning a device by host ([1861a60](https://github.com/stupside/castor/commit/1861a60507f2ad495d704b0b9b3c0c67767fd78b))
* **media:** correct ProbeInfo's blanket unknown-value doc ([eaaae7c](https://github.com/stupside/castor/commit/eaaae7cfaaa8e3a4109ed92c76bf144ef71a3a87))


### Build System

* **docker:** attach an SPDX SBOM and SLSA provenance to the image ([aaaf0ee](https://github.com/stupside/castor/commit/aaaf0ee26c520340b6347011c98f7efde79713e2))
* **docker:** build image with docker bake ([cdb9de6](https://github.com/stupside/castor/commit/cdb9de6338cd787e5e8cd80e2bde43ed7076310b))

## [1.7.1](https://github.com/stupside/castor/compare/v1.7.0...v1.7.1) (2026-07-22)


### Bug Fixes

* **docker:** hw capable ffmpeg with good flag support ([#43](https://github.com/stupside/castor/issues/43)) ([44460a9](https://github.com/stupside/castor/commit/44460a9768fff628996906a521565ed2b872bd69))


### Documentation

* add Trendshift badge ([016a64a](https://github.com/stupside/castor/commit/016a64afabcd34dc7c9420050d77aec17192ad53))
* restructure installation, configuration, and docker sections ([8ecabb2](https://github.com/stupside/castor/commit/8ecabb22112cbc0dd670277e8e621f7a973cef24))

## [1.7.0](https://github.com/stupside/castor/compare/v1.6.2...v1.7.0) (2026-07-21)


### Features

* show cast target device in browse header ([986b3ee](https://github.com/stupside/castor/commit/986b3eef5b4968100676589d4cb6773ef76e93ae))


### Bug Fixes

* **cast:** return error from BuildPlan instead of panicking for unknown device type ([b4c9a6b](https://github.com/stupside/castor/commit/b4c9a6b43e4dfa6be0d8a1250968a7d33bf288a2))
* **cmd:** use CLI framework for --debug flag instead of scanning os.Args ([d4c307b](https://github.com/stupside/castor/commit/d4c307b4ce40f6ffe37ea971e18ab3ae4d66f625))
* config yaml should be optional ([#38](https://github.com/stupside/castor/issues/38)) ([33eea9f](https://github.com/stupside/castor/commit/33eea9faa9e3ab8d146210a9f174e6918b73dc1b))
* **docker:** cli cannot run in castor because of glibc version ([#40](https://github.com/stupside/castor/issues/40)) ([18b6a88](https://github.com/stupside/castor/commit/18b6a88a6a59b5d3ffe9ab3f6947a50ea6dfa82e))
* suppress unchecked Close() lint warnings ([88be120](https://github.com/stupside/castor/commit/88be1209f3569d5bd10eeb3b7962786c11ff6a90))
* wire picked device name into config before browse ([c2fa73f](https://github.com/stupside/castor/commit/c2fa73fd4464eca37bf63ac66a324989261e84ab))


### Refactors

* **cast:** collapse deviceConnector and cueSource single-implementation interfaces ([a9f92dd](https://github.com/stupside/castor/commit/a9f92dd103ad4f3c76c3550d8b912e79c9e32f11))
* **media:** simplify FormatForContentType to return (FormatInfo, bool) ([521205c](https://github.com/stupside/castor/commit/521205cef3b5dbf8d24440ddd39b0313e9487cbb))
* remove subtitle font customization support ([d78d5ed](https://github.com/stupside/castor/commit/d78d5ed0a5f43672a410f95023d0679b824f5539))
* **source:** deduplicate MIME tables and unexport Extractor.Extract ([5858b52](https://github.com/stupside/castor/commit/5858b5260884a906ba2eff184fcb2aa11a1c9852))
* **tmdb:** remove dead Page.HasMore method and SearchResult.GenreIDs field ([42c419d](https://github.com/stupside/castor/commit/42c419dc118df0a7ec4a0acd028f074dbe6e00e7))
* **whisper:** collapse WordSink interface and unexport EnsureModel/EnsureVADModel ([142e2ec](https://github.com/stupside/castor/commit/142e2ec53a3bbb5a1f9bf107c8efba38e21f1b14))


### Documentation

* **browse:** remove stale comment on inspector.load ([bebb2b2](https://github.com/stupside/castor/commit/bebb2b28b1509f8a1dad9295c2cb378a8e7853f1))

## [1.6.2](https://github.com/stupside/castor/compare/v1.6.1...v1.6.2) (2026-07-20)


### Bug Fixes

* drop component prefix and use v in release tags ([8c6a853](https://github.com/stupside/castor/commit/8c6a85383c8da1f3fed4a02cb725f73b62277a08))
* remove v prefix from cask download URL ([62c7703](https://github.com/stupside/castor/commit/62c770360ff4a7c7429ec3fc9cb65a0ea1fecd75))


### Documentation

* document resolver max_height option ([5952564](https://github.com/stupside/castor/commit/59525649ec6e47218997317ed9a0f42882b8d977))


### Continuous Integration

* skip push CI on main ([cfec78c](https://github.com/stupside/castor/commit/cfec78c88f85a0429cbccebdbc59448ebdbb4098))

## [1.6.1](https://github.com/stupside/castor/compare/castor-1.6.0...castor-1.6.1) (2026-07-20)


### Bug Fixes

* **dlna:** drive AVTransport and ConnectionManager v1, v2 and v3 ([#23](https://github.com/stupside/castor/issues/23)) ([b18f045](https://github.com/stupside/castor/commit/b18f0451c31e83e8c168190f91eb17a3eb64ed9b))
* pass ggml include path to cmake for Metal .m files ([4b70efd](https://github.com/stupside/castor/commit/4b70efd838113af32b9634acc3d96a8a6039f661))


### Continuous Integration

* fix empty release version and release on ci commits ([a241612](https://github.com/stupside/castor/commit/a241612fe21fcd4e1039e3a3500fe8c89ca26484))

## [1.6.0](https://github.com/stupside/castor/compare/castor-v1.5.0...castor-1.6.0) (2026-07-20)


### Features

* live-edge pacing at realtime with no burst ([4feef28](https://github.com/stupside/castor/commit/4feef282befbe8cebe5a96e343d4a5a431fdfdec))


### Bug Fixes

* reconnect on HTTP 429 with backoff ([a2e6eb5](https://github.com/stupside/castor/commit/a2e6eb5f78bb434f94acc64d2c0b481d6accba5e))
* remove non-canonical timestamp gate from LA-2 ([0b789d4](https://github.com/stupside/castor/commit/0b789d49341cf301dd2fe33fc64b2f608aa60248))


### Refactors

* split HLS fetch from parse ([d1f44dd](https://github.com/stupside/castor/commit/d1f44dd2a5ee940fc2c033ec163e2c4da6989381))

## [1.5.0](https://github.com/stupside/castor/compare/castor-v1.4.3...castor-v1.5.0) (2026-07-20)


### Features

* add badges to the readme ([cf33c6d](https://github.com/stupside/castor/commit/cf33c6dc631297bd3e9a75af9eb3e2907c1da00c))
* add better feedbacks ([cb5b4e3](https://github.com/stupside/castor/commit/cb5b4e3361dac6ab36766b9b423984cd2bc805bb))
* **browse:** genre discovery, rich metadata, and componentized TUI ([898dcdd](https://github.com/stupside/castor/commit/898dcdd45f4520eaf1551c8fd5ff66174388cbca))
* **browse:** tmdb browse tui ([abe7305](https://github.com/stupside/castor/commit/abe73054e6567810001b9d4e077d572c70380cc9))
* **cast:** auto-detect the local interface from the default route ([d36085d](https://github.com/stupside/castor/commit/d36085d825a7f212f8b8e480f6d8e515f9784052))
* **cast:** read-once spooled pipeline with staged execution ([d11493b](https://github.com/stupside/castor/commit/d11493b405cd9bc78d62ff5714bdda25e559ad53))
* **cmd:** load config lazily so scan and info need none ([106afcb](https://github.com/stupside/castor/commit/106afcbc65f836fe142ea8c8fa0047798394624c))
* **config:** default every setting except device and sources ([b544edc](https://github.com/stupside/castor/commit/b544edcae983cc7e13039127e29985312ec3b449))
* discover chromecast devices via mDNS ([20993bc](https://github.com/stupside/castor/commit/20993bc80210514a363dfb1f19703ef631eb49a8))
* discover Chromecast devices via mDNS ([e757f7a](https://github.com/stupside/castor/commit/e757f7aae7913a76d20e8a3012f5760db3f4e389))
* dive into iframe to trigger loading video ([eabc76f](https://github.com/stupside/castor/commit/eabc76f219977fa2158e8bdf05ef150a2acb5954))
* don't use ring buffer anymore ([172f1dc](https://github.com/stupside/castor/commit/172f1dcf81b223d57ed4e557cb41839313dbddd8))
* drop short streams when ranking candidates ([dd93e4d](https://github.com/stupside/castor/commit/dd93e4d79cb1ba75d261b520175249e3e13a4d52))
* first commit ([849910a](https://github.com/stupside/castor/commit/849910acaf53265206dfb7d8ce55ae92ffe80da5))
* make logs a little bit better looking ([4bfa393](https://github.com/stupside/castor/commit/4bfa39300f2ac05981bc61ef810ffb3143f052ba))
* **release:** static CGO whisper.cpp via matrix + zig cross-compilation ([48feee9](https://github.com/stupside/castor/commit/48feee98c2c2f88d1b68146b81ea656e5276117f))
* replay real browser headers to ffmpeg and ffprobe ([7ef788f](https://github.com/stupside/castor/commit/7ef788f06d4f35264d4ce99c696bf11cf11fbb56))
* simplify browse tui access ([7b13c18](https://github.com/stupside/castor/commit/7b13c18d830fc63c31ab7720589ab2588c39a26a))
* **tmdb:** add genre, discover, and details endpoints ([3bac0d5](https://github.com/stupside/castor/commit/3bac0d58bdb1bf82475988610940201a792cbc00))
* update docker run instruction with working proxy ([cf5e010](https://github.com/stupside/castor/commit/cf5e010c094690d6531a1534d144094dbfbcd976))
* **whisper:** in-process transcription via whisper.cpp ([a09d67d](https://github.com/stupside/castor/commit/a09d67df125034414c74d4544452c36e3156691a))
* **whisper:** stream subtitles via LocalAgreement-2, VAD, and a realtime-paced encoder ([1386dec](https://github.com/stupside/castor/commit/1386dec6d97f7cefda50571ad2c55ce2c6574f2d))


### Bug Fixes

* apply HLS-only ffmpeg input flags to HLS sources only ([60207bc](https://github.com/stupside/castor/commit/60207bc6e8a8cbf8751844fa799e42407985b264))
* clear quarantine xattr in cask postflight ([1d15a29](https://github.com/stupside/castor/commit/1d15a2921e729eecbf2d18beaeba5d1a18f7da07))
* clear quarantine xattr in cask postflight so castor runs after brew install ([c425683](https://github.com/stupside/castor/commit/c425683143f633e7de94d1406fd3328302fc543c)), closes [#17](https://github.com/stupside/castor/issues/17)
* **config:** keep defaults when a section is present but empty ([bc9fd8b](https://github.com/stupside/castor/commit/bc9fd8b02ac438f293bfbc4e4c72705390824e36))
* **dlna:** stop pacing delivery to the renderer ([81183ee](https://github.com/stupside/castor/commit/81183ee383eb342899419cc7bbf7434ab6fa3baa))
* docker image has old ffmpeg version ([0affafa](https://github.com/stupside/castor/commit/0affafa4d39ff3bc0fda9b954a0b77693230dbae))
* **docker:** install the ffmpeg/chromium/TLS runtime the pipeline needs ([bd1cb14](https://github.com/stupside/castor/commit/bd1cb14ae2a3119f88822e47ad610c7b2685c96e))
* **extract:** pass --disable-dev-shm-usage to chromium ([a793431](https://github.com/stupside/castor/commit/a79343150288396fb18723679cec9620aa77e6b1))
* **extract:** reap headless Chrome on session teardown ([aa56480](https://github.com/stupside/castor/commit/aa5648077a1546b903692ae796d2e68c5a4822a3))
* let real request headers win over header-less captures ([b9f6632](https://github.com/stupside/castor/commit/b9f6632b34e31bcc58f3831d1a16cddc36969025))
* **release:** build whisper with GGML_NATIVE=OFF for portable binaries ([98efaa8](https://github.com/stupside/castor/commit/98efaa8b0ac6c87abcebe53152a7b4d543f79a82))
* **release:** ignore .zig-cache and whisper build_* dirs ([d58ee28](https://github.com/stupside/castor/commit/d58ee28e5a4bec692a4ebabb7d756eb0b6acc6a3))
* **release:** matrix parallel whisper builds; stub install_name_tool for darwin cross ([114775c](https://github.com/stupside/castor/commit/114775c943d308511454189153714541ac20a3cd))
* **release:** native runners for whisper builds, no cross-compile hacks ([2c0b780](https://github.com/stupside/castor/commit/2c0b78037999b09cdf2d37a1ba6d6d88c307f5fc))
* **release:** replace Pro-only split/merge with single-runner zig cross-compilation ([976eab6](https://github.com/stupside/castor/commit/976eab61e302bb79bfd574565afbba1f308cf227))
* **release:** use MAJOR.MINOR.PATCH format for zig macOS target triple ([6ca20fd](https://github.com/stupside/castor/commit/6ca20fd530c83ae3986a7781982d0a4c8d1b86c3))
* **resolve:** drop decoy streams with no castable video+audio ([4d0f14d](https://github.com/stupside/castor/commit/4d0f14de0b6aaea442224a3106af89f4d4fd3642))
* send browser request headers to puller so hotlinked streams work ([5651dd9](https://github.com/stupside/castor/commit/5651dd9b0747d947d615d1eb194bfc7477598a12))
* send browser request headers to puller so hotlinked streams work ([ca50081](https://github.com/stupside/castor/commit/ca50081758673da2b4262c11069eb5128520fcf3)), closes [#14](https://github.com/stupside/castor/issues/14)
* stream buffers too much ([eeb5bb9](https://github.com/stupside/castor/commit/eeb5bb995308d3838b5294d520578a0e788a39b7))
* stream can stop after some time ([e1aef10](https://github.com/stupside/castor/commit/e1aef10029e24f5fe276139e0fcda3914cbced3e))


### Refactors

* **cast:** split cue shaping out of whisper into a cue package ([1e2ea3c](https://github.com/stupside/castor/commit/1e2ea3c7ee53c064452223835ba26781f44f5572))
* **cmd:** typed config wiring ([a5fcc76](https://github.com/stupside/castor/commit/a5fcc761f6f26535048e5caa7a067c8efa73ade1))
* **config:** compose per-package configs ([067977b](https://github.com/stupside/castor/commit/067977b2bc235ded0011f9864265570e8278532d))
* **device:** flatten renderers behind a connect factory ([4c02e50](https://github.com/stupside/castor/commit/4c02e50085e37e577fdbd23b519b3cdb73c0f2a2))
* make sources an array without names, remove --source flag ([657d041](https://github.com/stupside/castor/commit/657d0414d8619b267331ab80da168af71f48a933))
* **media:** add http header helpers ([6360bf9](https://github.com/stupside/castor/commit/6360bf9726e54594ff2c8ef0a432446a6967d7e8))
* mirror DLNA discovery on the chromecast pattern ([afa52f1](https://github.com/stupside/castor/commit/afa52f1f31e3a1b667786d97c81e3360928d3964))
* modernize Discover and gate device interface impls ([b277fef](https://github.com/stupside/castor/commit/b277fefb2df9be2d52604fbf8c0ddb38d97aa326))
* **replay:** remove the now-unused token bucket ([7858d0e](https://github.com/stupside/castor/commit/7858d0eaa0fecede13e122e76e3760c7a274fb8a))
* **source:** group extraction and resolution under internal/source ([c0eeee4](https://github.com/stupside/castor/commit/c0eeee402cc3980e7c2810177c96adbcdbc3c38a))
* use explicit 2xx range check instead of the /100 trick ([3999cab](https://github.com/stupside/castor/commit/3999cab68015a21bb5229805d68a95fd54bcec91))


### Documentation

* add a castor mascot to the README ([be9cd9b](https://github.com/stupside/castor/commit/be9cd9b9b67ae3e61940306927d869badb7345b1))
* document Docker usage ([ab0dfbd](https://github.com/stupside/castor/commit/ab0dfbda1794f35746c405400c84b3781d2fce75))
* document subtitle generation and source build ([b90c621](https://github.com/stupside/castor/commit/b90c62114d7ab7eca314e8b511818a7aad954897))
* drop stale references to the send pacer ([8157dd9](https://github.com/stupside/castor/commit/8157dd9071cb3f7a01a2d51d2d4f939907f35ffd))
* minimal config and direnv setup ([f925ca9](https://github.com/stupside/castor/commit/f925ca9584891fa57c2f00ce387f9dd0e62fb1bf))
* overhaul README, add CONTRIBUTING and SECURITY ([e010f18](https://github.com/stupside/castor/commit/e010f181ba2742dd5349910dfe05ed0de8522bd5))
* **readme:** add Installation section (Homebrew, Docker, source) ([a1c5d13](https://github.com/stupside/castor/commit/a1c5d1399d36a070ab1e43652fbf0cac38540148))
* **readme:** fix stale commands, add config quickstart and screenshots ([b01c55e](https://github.com/stupside/castor/commit/b01c55edc1a5a2428ffe5a9c93be0ff30e9f3ff9))

# <img src="doc/icon/png/beedance-512.png" alt="" width="48" align="center"> BeeDance: Evaluator, Transpiler & Compiler/VM of the IEC 61131 environment in Go!

`beedance` is an interpreter and toolkit for the IEC 61131-3 industrial automation programming languages. It reads and runs all five: Structured Text (ST), Instruction List (IL), Sequential Function Chart (SFC), Ladder Diagram (LD) and Function Block Diagram (FBD). It serves as a powerful foundation for building compilers, analysis tools, and virtual controllers for PLCs.

*   **Three engines** held to the same results: a tree-walking evaluator, a bytecode compiler and VM, and a transpiler to Go source. The VM also builds for microcontrollers with TinyGo ([On microcontrollers](#on-microcontrollers)).
*   **A debugger** with breakpoints and stepping by statement or scan, in VS Code or any editor that speaks the Debug Adapter Protocol, and in a web page.
*   **PLCopen TC6 XML** import and export, and LD, FBD and SFC drawn as SVG.
*   **Tests** (`PROGRAM TEST_...`) run on every engine and compared scan by scan, against a plant model or real I/O.

```sh
go install github.com/apiarytech/beedance@latest
```

## Implemented Features

`beedance` supports a comprehensive set of features from the IEC 61131-3 standard:

*   **Programming Languages:**
    *   **Structured Text (ST):** Full support for expressions, assignments, and control flow.
    *   **Instruction List (IL):** A functional IL interpreter that supports operators like `LD`, `ST`, `JMP`, `CAL`, `RET`, and arithmetic/logic instructions.
    *   **Sequential Function Chart (SFC):** A comprehensive implementation including:
        *   Steps (`INITIAL_STEP`, `STEP`) and `TRANSITION`s.
        *   Action blocks with standard qualifiers (`N`, `S`, `R`, `P`, `P1`, `P0`).
        *   Timed action qualifiers (`D`, `L`, `SD`, `DS`, `SL`).
        *   Simultaneous divergence (fork) and convergence (join).
        *   Graphical SFC in PLCopen XML, imported into the text form and exported from it, and charts drawn as SVG.
    *   **Ladder Diagram (LD) and Function Block Diagram (FBD):** written in beedance's text form (`LD ... END_LD`, `FBD ... END_FBD`) or as graphical PLCopen XML, lowered to ST so they run alike in the evaluator, the VM and the transpiler, and drawn as SVG. See [doc/language.md](doc/language.md).

*   **PLCopen XML:** import and export of PLCopen TC6 XML v2.01 projects, the exchange format of most IEC 61131-3 tools, with LD, FBD and SFC bodies as graphical diagrams. See [doc/plcopen.md](doc/plcopen.md).

*   **Program Organization Units (POUs):**
    *   `PROGRAM`, `FUNCTION`, and `FUNCTION_BLOCK` declarations.
    *   `EN`/`ENO` (Enable/Enable Out) mechanism for function blocks.
    *   `VAR_INPUT`, `VAR_OUTPUT`, `VAR_IN_OUT`, `VAR`, `VAR_GLOBAL`, `VAR_EXTERNAL`, `VAR_ACCESS`, and `VAR_TEMP` blocks.

*   **Namespaces:** Full support for `NAMESPACE` blocks to organize POUs and data types into hierarchical scopes, preventing naming conflicts when using libraries. Nested namespaces (e.g., `MyCompany.MyLibrary`) are also supported.

*   **Object-Oriented Programming (OOP):** Full support for object-oriented principles, enabling more modular and reusable code. This includes `INTERFACE` definitions, `FUNCTION_BLOCK` inheritance via `EXTENDS`, interface adherence with `IMPLEMENTS`, and `ABSTRACT` function blocks, methods, and properties. Methods can access their own instance via the `THIS` pointer and call parent implementations using `SUPER`.

*   **Data Types:**
    *   **Elementary Types:** Full range of `SINT`, `INT`, `DINT`, `LINT`, `USINT`, `UINT`, `UDINT`, `ULINT`, `REAL`, `LREAL`, `BOOL`, `STRING`.
    *   **Time & Date Types:** `TIME`, `DATE`, `TIME_OF_DAY` (TOD), and `DATE_AND_TIME` (DT).
    *   **Bit-String Types:** `BYTE`, `WORD`, `DWORD`, `LWORD` with bitwise operators.
    *   **Derived Types:** `STRUCT`, enumerated types, and subrange types.
    *   **Complex Types:** `ARRAY` literals, indexing, and manipulation functions.

*   **Standard Library:**
    *   **Function Blocks:** `TON`, `TOF`, `TP`, `CTU`, `CTD`, `CTUD`, `R_TRIG`, `F_TRIG`, `SR`, `RS`.
    *   **Built-in Functions:** A rich library including type conversions (`INT_TO_REAL`), arithmetic (`ADD`, `SQRT`, `ABS`), string manipulation (`LEFT`, `MID`, `FIND`, `CONCAT`), array functions (`INSERT`, `DELETE`), and more.
*   **Debugging:** a `PROGRAM` debugged scan by scan, on the VM, on the evaluator, or transpiled to Go and run in a process of its own, in VS Code or any editor that speaks the Debug Adapter Protocol (`beedance -dap`): breakpoints with conditions, stepping over, into and out of calls and by scan, a disassembly view stepped by instruction, the program's variables and each call's locals (writable), forcing variables and I/O, and online change, with the variables carried over. See [doc/debugging.md](doc/debugging.md).

*   **System Configuration:**
    *   Full support for `CONFIGURATION`, `RESOURCE`, and `TASK` blocks.
    *   Program instantiation with task assignment (`WITH`).
    *   Instance-specific parameterization via `VAR_CONFIG`.

## Core Features & Design Philosophy

The design of `beedance` is centered around creating a high-quality, maintainable, and strictly compliant implementation of the IEC 61131-3 standard.

### Advanced Parser Design
The project is built upon a **Pratt (Top-Down Operator Precedence) parser**. This modern parsing technique is exceptionally well-suited for handling the complexities of computer language grammars. It allows for a clean, efficient, and easily extensible implementation that can gracefully handle operator precedence, prefix operators, and infix expressions.
The parser also features a robust **panic-and-recover** error handling strategy. This allows it to log detailed syntax errors without halting, synchronize to the next valid statement, and continue parsing the rest of the file. This makes it highly resilient to errors in source code and provides better feedback to the developer.

### Clean & Modular Architecture

A core principle of `beedance` is a clean, modular architecture with a clear separation of concerns. This makes the codebase easy to understand, maintain, and extend. The key packages include:


*   **`stdlib`:** The standard library, containing the Go implementations for all stateless built-in functions (e.g., `SIN`, `LEN`, `CONCAT`). It acts as a "plugin" that registers its functions with the `object` package at startup.

*   **`parser`:** A powerful and efficient **Pratt (Top-Down Operator Precedence) parser** that consumes tokens from the lexer and produces a clean Abstract Syntax Tree (AST).

*   **`evaluator`:** A tree-walking interpreter that directly executes the AST. It is responsible for managing stateful logic, such as variable environments and the execution of standard function blocks (`TON`, `CTU`, etc.).

*   **`compiler` & `vm`:** A bytecode compiler and virtual machine that provide a faster alternative to the evaluator. These components are fully decoupled from the evaluator and can be used independently.

*   **`diagram`:** The model of the graphical languages: LD and FBD in their text form and in PLCopen XML, lowered to ST, and SFC charts; it lays out and draws all three as SVG.

*   **`plcopen`:** Import and export of PLCopen TC6 XML.

*   **`transpiler`:** A source-to-source compiler that translates the iec61131 AST into human-readable and efficient Go code. This enables integration with Go-native runtimes and compilation to native binaries or WebAssembly.

*   **`vmdebug`:** A debugger for a `PROGRAM` on any of the three engines: breakpoints on source lines, stepping by statement, instruction (on the VM) or scan, the variables and locals, forcing, and online change. On the VM it runs on the line table the compiler keeps with the bytecode and a hook in the VM, which costs nothing when no debugger is attached; on the evaluator, on hooks in the evaluator; on the go engine, on hooks the transpiler puts in the generated Go, spoken to over the process's pipes.

*   **`dap`:** The Debug Adapter Protocol over `vmdebug`, so VS Code and other editors can debug a program (`beedance -dap`).

*   **`lower` and `sfc`:** The passes every engine runs before it compiles, evaluates or transpiles (edges, `EN`/`ENO`, formal calls), and SFC lowered to ST, so the three engines agree.

*   **`analyzer`:** Static analysis without running the program (`beedance -lint`).

*   **`ide`:** The language half of an editor: definitions, references, hover, completion, rename, and diagrams edited by gestures and shown live.

*   **`sil`:** Unit tests (`PROGRAM TEST_...`) on every engine, compared scan by scan; I/O from a plant model, or from real I/O through a rig over the rig protocol.

*   **`wasm`:** The toolchain and the debugger as a WebAssembly module, for a browser or a WASI runtime.

*   **`embedded`:** The VM as firmware for microcontrollers, built with TinyGo; see [On microcontrollers](#on-microcontrollers).

Every package, with what it does, is in [doc/architecture.md](doc/architecture.md).

This modular design allows components like the compiler and VM to operate without any dependency on the evaluator, enabling the creation of lightweight, high-performance tools.
### Powerful Macro Engine

`beedance` includes a powerful, Lisp-inspired macro engine that operates as a pure compile-time pre-processing step. Macros are defined using `MACRO` syntax and allow developers to perform advanced code generation before the program is compiled, transpiled, or evaluated.

Key features of the macro system include:
*   **AST-to-AST Transformation:** Macros take code (as AST nodes) for their arguments and produce new AST nodes.
*   **Unquoting with `EVAL`:** The `EVAL` function allows arguments to be evaluated within the macro's expansion context.
*   **Code Generation with `EXPR`:** The `EXPR` function "quotes" a block of code, turning it into an AST fragment that can be injected back into the program.
*   **Seamless Integration:** The macro expansion pass is integrated into all backends (evaluator, compiler/VM, and transpiler), ensuring that macros can be used to generate code for any target.

```iecst
(* Example of a macro expands to `(2 + 4)` at compile time.*)
VAR
	my_macro : MACRO := macro(a, b) { EXPR(EVAL(a) + EVAL(b)); };
END_VAR
my_macro(1 + 1, 2 + 2);
```
### Standards Compliance
### Extensible Backend Architecture

Beyond its tree-walking evaluator, `beedance` is designed with a flexible backend architecture. The AST produced by the parser can be consumed by different components, allowing for multiple execution or compilation strategies. This makes it possible to add new backends, such as:

*   **Go Compiler:** A compiler that translates IEC 61131-3 source code directly into Go source code. This enables further compilation to highly-optimized native binaries or WebAssembly (WASM) modules using tools like TinyGo.
*   **VM Compiler:** A compiler that generates bytecode for a custom, high-performance virtual machine, offering a significant speed advantage over direct evaluation.
*   **WebAssembly toolchain:** The parser, evaluator, compiler, VM and test runner themselves as a WebAssembly module, for a browser playground and for software-in-the-loop tests under a WASI runtime (see [wasm](wasm/README.md)).

A primary goal of `beedance` is to adhere as closely as possible to the IEC 61131-3 standard. The flexible parser architecture is key to achieving this.

For example, the parser is designed to be context-aware. This allows it to correctly differentiate between language elements like an Instruction List (IL) operator and a variable with the same name. By understanding the context in which a token appears, the parser avoids the need to reserve operators as keywords, which would be a deviation from the standard and would limit identifier naming for programmers. This commitment ensures that code written for `beedance` is portable and predictable for engineers familiar with the standard.

## On microcontrollers

The compiler and the VM do not import the evaluator, so a program's bytecode runs on a microcontroller with the VM alone, built with TinyGo for the Raspberry Pi Pico (RP2040, RP2350) and the ESP32 family (ESP32, -C3, -S3, -C6). See [doc/embedded.md](doc/embedded.md).

| Package | What it gives a firmware |
|---|---|
| `embedded` | `beedance -embedded` writes a Go program that runs a `PROGRAM` on the VM, scan by scan |
| `embedded/harden` | The PLC the program runs on: survives memory faults (a scrubbed checksum of the image, RETAIN in two copies), takes a new program while it runs into two slots of flash, on trial, and rolls it back on a fault. Two hooks are left to the firmware: `Admit` vets a new program before it is kept, `Halt` can stop the scans to the safe state |
| `embedded/boot` | The app's side of the Pico bootloader: firmware updates on trial, rolled back unless confirmed |
| `embedded/device` | Which board it runs on: the chip's model and a serial unique to the board (the flash's unique ID on a Pico, the factory MAC on an ESP32) |
| `embedded/rig/pico` | A hardware-in-the-loop rig on a Pico: `beedance -test -io serial:...` runs the tests against its pins; `identify` returns its serial, model and firmware version |
| `embedded/picosim`, `embedded/esp32sim` | The firmware on an emulated Pico (rp2040js) or ESP32 (Espressif's QEMU) in Docker, so CI tests it without a board |
| `embedded/bench` | The three engines measured on the boards: speed and size |

The rig protocol, and tests against real I/O, are in [doc/hil.md](doc/hil.md).

## Getting Started

The primary way to use `beedance` is through its command-line interface, which supports evaluation (REPL, file execution) and compilation.

### Toolchain

Go 1.27.3 or later; TinyGo 0.44.0 for the microcontroller builds ([doc/development.md](doc/development.md)). TinyGo 0.44.0 lets the ESP32-C3 and ESP32-S3 ROMs load its images directly, even with large flash segments, so [embedded/esp32sim](embedded/esp32sim/README.md) no longer needs ESP-IDF's bootloader on those two chips. Do not go back past 0.43.0, which fixed three problems beedance's embedded targets had with 0.42.0:

*   **VM runtime errors on Xtensa.** `VM.Run` recovers a panic in a program (an index out of range, a division by zero) and returns it as an error. TinyGo 0.42.0 could not recover a panic on Xtensa, so on the ESP32 and ESP32-S3 such a program stopped the firmware instead. 0.43.0 adds panic recovery on Xtensa.
*   **Goroutine stack alignment on the ESP32 family.** Goroutine stacks come from the heap, and the heap was not 16-byte aligned as the RISC-V and Xtensa calling conventions require. 0.43.0 aligns it.
*   **ESP32-C6 `.rodata` placement.** `.rodata` could end up at an address that did not match its flash offset, and ESP-IDF's bootloader then refused the app. Our C6 linker script padded `.text` to work around it. 0.43.0 aligns `.rodata` to its flash offset upstream, so the workaround is gone and the script asserts both segments line up.

TinyGo also has an ESP32-H2 target (`esp32h2-devkitm-1`), not yet tried on a board ([embedded/esp32sim](embedded/esp32sim/README.md)).

### Command-Line Flags

You can run `beedance` with the following flags. By default (with no flags), it runs the interactive REPL using the tree-walking evaluator.

*   **No flags:** Starts the interactive REPL (evaluator mode).
    ```sh
    go run main.go
    ```
*   **`-vm`:** Use the bytecode virtual machine instead of the default tree-walking evaluator. This flag can be combined with the REPL, `-iec`, or `-e`.
    ```sh
    go run main.go -vm
    ```
*   **`-iec <path>`:** Executes a program from a source file (e.g., `.st`).
    ```sh
    go run main.go -iec /path/to/your/program.st
    ```
*   **`-e "<string>"`:** Evaluates a single string of code.
    ```sh
    go run main.go -e "MyVar := 10 + 20;"
    ```
*   **`-trace`:** Traces beedance's parser: each parsing function as it is entered and left, for finding out why a source parses as it does. It does not trace a program as it runs; to debug a program, see `-dap`. This can be combined with other flags.
    ```sh
    go run main.go -trace -iec /path/to/your/program.st
    ```
*   **`-go <path>`:** Transpiles an IEC 61131-3 source file into a Go source file. This flag must be used in conjunction with `-iec`.
    ```sh
    go run main.go -iec /path/to/your/program.st -go /path/to/output.go
    ```
*   **`-embedded <path>`:** Writes a Go file that runs the first `PROGRAM` of the `-iec` file on the VM, scan by scan (`-interval` apart, 100 ms by default), for a microcontroller. Build it with TinyGo. See [doc/embedded.md](doc/embedded.md#generating-a-plc-program).
    ```sh
    go run main.go -iec /path/to/your/program.st -embedded main.go -interval 20ms
    ```
*   **`-test FILE.st...`:** Runs the `PROGRAM TEST_...` unit tests in the files on a simulated clock, on both the evaluator and the VM (with `-engines all`, also transpiled to Go), and compares the engines scan by scan. Exits 0 if all pass, 1 if a test fails or the engines disagree, 2 if parsing fails. See [doc/cli.md](doc/cli.md#unit-tests).
*   **`-lint FILE.st...`:** Checks the files without running them: unused variables, unreachable code, implicit narrowing, outputs written in more than one place, loops that never end or may overrun the cycle time, and the PLCopen coding guidelines. Exits 0 when clean, 1 on a warning or an error, 2 if parsing fails. See [doc/analyzer.md](doc/analyzer.md).
    ```sh
    go run . -test -interval 10ms lib.st tests.st
    ```
*   **`-dap`:** Serves the Debug Adapter Protocol on stdin and stdout: an editor launches `beedance -dap` to debug a `PROGRAM` on the engine its launch configuration names, the VM by default (VS Code through the beehive Studio extension). `-dap-log FILE` records every message. See [doc/debugging.md](doc/debugging.md).
    ```sh
    beedance -dap
    ```
*   **`-version`:** Prints the application version.
    ```sh
    go run main.go -version
    ```

### Examples

#### Running the REPL
You can start the REPL with either the evaluator (default) or the VM.
```sh
# Start REPL with the evaluator
go run .

# Start REPL with the virtual machine
go run . -vm
```

#### Executing a File
The `-iec` flag can be combined with `-vm` to choose the execution engine.
```sh
# Execute a file with the evaluator
go run . -iec /path/to/your/program.st

# Execute a file with the virtual machine
go run . -vm -iec /path/to/your/program.st
```

#### Transpiling to Go
The `-go` flag allows you to convert an IEC 61131-3 Structured Text file into a Go source file. This is useful for integrating with Go-native runtimes like `royaljelly`.

```sh
# Transpile a .st file to a .go file
go run . -iec /path/to/your/program.st -go /path/to/transpiled.go
```


#### Simple State Machine in Structured Text

The following example demonstrates a simple timed-state machine using a `TON` (Timer On-Delay) function block and a `CASE` statement. This code can be saved in a file (e.g., `traffic_light.st`) and executed with `go run main.go -iec traffic_light.st`.

```iecst
PROGRAM Traffic_Light
	VAR
		State : INT := 0;
		StateTimer : TON;
		EnableTimer : BOOL;
		Green_Light : BOOL;
		Yellow_Light : BOOL;
		Red_Light : BOOL;
	END_VAR

	(* A single, clear call to the timer instance on every scan. *)
	(* The IN parameter is controlled by the state machine logic. *)
	StateTimer(IN := EnableTimer, PT := T#5s);

	CASE State OF
		0: (* Green State *)
			Green_Light  := TRUE;
			Yellow_Light := FALSE;
			Red_Light    := FALSE;
			EnableTimer  := TRUE; (* Timer runs during this state *)

			IF StateTimer.Q THEN
				State := 1;
				EnableTimer := FALSE; (* Reset timer for the next state *)
			END_IF

		1: (* Yellow State *)
			Green_Light := FALSE;
			Yellow_Light := TRUE;
			Red_Light    := FALSE;
			EnableTimer  := TRUE;

			IF StateTimer.Q THEN
				State := 2;
				EnableTimer := FALSE;
			END_IF

		2: (* Red State *)
			Green_Light  := FALSE;
			Yellow_Light := FALSE;
			Red_Light := TRUE;
			EnableTimer  := TRUE;

			IF StateTimer.Q THEN
				State := 0;
				EnableTimer := FALSE;
			END_IF
	END_CASE
END_PROGRAM
```

## Licensing

This project is dual-licensed under the terms of the **GNU General Public License version 2 (GPLv2)** and a **commercial license**.

*   **Open Source Usage:** If you are developing open-source software, you are free to use `beedance` under the terms of the GPLv2.
*   **Commercial Usage:** If you wish to use this software in a proprietary, closed-source application, you must purchase a commercial license.

Please see the `LICENSE.md` and `gpl-2.0.md` files for more details.

## Code of Conduct

This project and everyone participating in it is governed by the
`beedance` Code of Conduct. By participating, you are
expected to uphold this code.

## Contributing

Contributions are welcome and greatly appreciated! `beedance` aims to be a high-quality, standards-compliant toolkit, and community contributions are vital to achieving that goal.

If you'd like to contribute, please follow these general steps:

1.  **Open an Issue:** Before starting significant work, please open an issue on GitHub to discuss your proposed changes. This could be a bug report, a feature request, or a suggestion for improvement. This helps ensure your contribution aligns with the project's direction and avoids duplicate effort.
2.  **Fork the Repository:** Create your own fork of the `beedance` repository.
3.  **Create a Branch:** Work on a separate feature branch for your changes (`git checkout -b feature/my-new-feature`).
4.  **Commit Your Changes:** Make your changes and commit them with clear, descriptive messages.
5.  **Submit a Pull Request:** Push your branch to your fork and open a pull request against the main `beedance` repository. Please link the pull request to the issue you opened.

We appreciate your help in making `beedance` a better tool for the industrial automation community!

See [CONTRIBUTING.md](CONTRIBUTING.md) for how to file issues and submit
code (contributors sign the [CLA](CLA.md) once, because beedance is
dual-licensed) and [SECURITY.md](SECURITY.md) for reporting a
vulnerability privately.
